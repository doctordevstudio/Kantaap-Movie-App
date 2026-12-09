package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------------------------
// Request protection for the Android app
//
//  1. Every body is encrypted with AES-256-GCM. The key comes from ECDH (P-256) between a fresh
//     client ephemeral key and the server's static key (public key pinned inside the app),
//     expanded with HKDF-SHA256. Forward secrecy per request, no session state on the server.
//  2. The ciphertext hash, path, timestamp, nonce and device id are signed with the device's
//     hardware-backed key (Android Keystore, ECDSA P-256). Forging a request needs that key.
//  3. Timestamps must be inside a small window and every nonce can be used only once.
//  4. At registration the Keystore attestation certificate chain can prove that the key lives in
//     secure hardware and belongs to an app signed with YOUR certificate.
// ---------------------------------------------------------------------------------------------

type srvKey struct {
	Kid      string
	Priv     *ecdh.PrivateKey
	PubBytes []byte
	TS       int64
}

func (a *App) reloadServerKeys(ctx context.Context) error {
	m, _, err := dbGetE[map[string]Obj](ctx, a.raw, "sec/keys")
	if err != nil {
		return err
	}
	keys := []srvKey{}
	for kid, o := range m {
		enc, _ := o["priv"].(string)
		raw, err := openStr(a.cfg.Secret, enc)
		if err != nil {
			logf("server key %s unreadable (SESSION_SECRET changed?): %v", kid, err)
			continue
		}
		kb, err := unb64(raw)
		if err != nil {
			continue
		}
		pk, err := ecdh.P256().NewPrivateKey(kb)
		if err != nil {
			continue
		}
		keys = append(keys, srvKey{Kid: kid, Priv: pk, PubBytes: pk.PublicKey().Bytes(), TS: int64(num(o, "ts"))})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].TS > keys[j].TS })
	if len(keys) == 0 {
		return errors.New("no usable server key")
	}
	a.keyMu.Lock()
	a.srvKeys = keys
	a.keyMu.Unlock()
	return nil
}

func (a *App) rotateServerKey(ctx context.Context) error {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pub := k.PublicKey().Bytes()
	kid := hex.EncodeToString(sha256Bytes(pub))[:8]
	if err := a.st.Set(ctx, "sec/keys/"+kid, Obj{"priv": sealStr(a.cfg.Secret, b64(k.Bytes())), "ts": nowMs()}); err != nil {
		return err
	}
	// keep the 3 newest keys so older app versions keep working during a rollout
	if m, ok := dbGet[map[string]Obj](ctx, a.raw, "sec/keys"); ok && len(m) > 3 {
		type kt struct {
			k  string
			ts float64
		}
		list := []kt{}
		for id, o := range m {
			list = append(list, kt{id, num(o, "ts")})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ts > list[j].ts })
		for _, x := range list[3:] {
			_ = a.st.Delete(ctx, "sec/keys/"+x.k)
		}
	}
	return a.reloadServerKeys(ctx)
}

func (a *App) keyFor(kid string) *srvKey {
	a.keyMu.RLock()
	defer a.keyMu.RUnlock()
	for i := range a.srvKeys {
		if kid == "" && i == 0 || a.srvKeys[i].Kid == kid {
			k := a.srvKeys[i]
			return &k
		}
	}
	return nil
}

type envReq struct {
	V   int    `json:"v"`
	Kid string `json:"kid"`
	D   string `json:"d"`
	K   string `json:"k"`
	N   string `json:"n"`
	T   int64  `json:"t"`
	C   string `json:"c"`
	S   string `json:"s"`
}

type appErr struct{ Code, Msg string }

func aerr(code, msg string) *appErr { return &appErr{code, msg} }

type appCtx struct {
	R      *http.Request
	IP     string
	Route  string
	Dev    *User
	Body   json.RawMessage
	sigMsg []byte
	sig    []byte
}

type appFn func(ctx context.Context, c *appCtx) (any, *appErr)

func newGCM(key []byte) cipher.AEAD {
	blk, _ := aes.NewCipher(key)
	g, _ := cipher.NewGCM(blk)
	return g
}

func parseECPub(der []byte) (*ecdsa.PublicKey, error) {
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pk, ok := k.(*ecdsa.PublicKey)
	if !ok || pk.Curve.Params().Name != "P-256" {
		return nil, errors.New("device key must be ECDSA P-256")
	}
	return pk, nil
}

func (c *appCtx) verifySig(pubDER []byte) bool {
	pk, err := parseECPub(pubDER)
	if err != nil {
		return false
	}
	h := sha256.Sum256(c.sigMsg)
	return ecdsa.VerifyASN1(pk, h[:], c.sig)
}

func proto(w http.ResponseWriter, code int, errCode string) {
	writeJSON(w, code, Obj{"ok": false, "error": errCode, "serverTime": nowMs()})
}

// appH wraps an app endpoint: decrypts and authenticates the request, runs fn, encrypts the reply.
func (a *App) appH(route string, needDev bool, maxBody int64, fn appFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		class := "app"
		if !needDev {
			class = "auth"
		}
		if !a.rateIP(w, r, class) {
			return
		}
		var env envReq
		if !readJSON(w, r, maxBody, &env) {
			return
		}
		skew := int64(a.sInt("security", "tsSkewSec")) * 1000
		if skew < 10000 {
			skew = 90000
		}
		now := nowMs()
		if env.V != 1 || env.T < now-skew || env.T > now+skew {
			proto(w, 400, "bad_time")
			return
		}
		nonce, e1 := unb64(env.N)
		eph, e2 := unb64(env.K)
		ct, e3 := unb64(env.C)
		if e1 != nil || e2 != nil || e3 != nil || len(nonce) != 12 || len(ct) < 16 {
			proto(w, 400, "bad_request")
			return
		}
		if a.nonces.seen(env.N+"|"+env.D, 2*skew) {
			proto(w, 409, "replay")
			return
		}
		sk := a.keyFor(env.Kid)
		if sk == nil {
			proto(w, 426, "unknown_key")
			return
		}
		peer, err := ecdh.P256().NewPublicKey(eph)
		if err != nil {
			proto(w, 400, "bad_request")
			return
		}
		shared, err := sk.Priv.ECDH(peer)
		if err != nil {
			proto(w, 400, "bad_request")
			return
		}
		path, ts := r.URL.Path, strconv.FormatInt(env.T, 10)
		plain, err := newGCM(hkdfSHA256(shared, nonce, []byte("kantaap/v1/req"), 32)).Open(nil, nonce, ct, []byte("KT1|"+path+"|"+ts+"|"+env.D))
		if err != nil {
			proto(w, 400, "bad_payload")
			return
		}
		sig, _ := unb64(env.S)
		c := &appCtx{R: r, IP: a.clientIP(r), Route: route, Body: plain, sig: sig,
			sigMsg: []byte("KT1\n" + path + "\n" + ts + "\n" + env.N + "\n" + env.D + "\n" + sha256Hex(env.C))}
		ctx := r.Context()
		var data any
		var ae *appErr
		switch {
		case !needDev:
			data, ae = fn(ctx, c)
		default:
			u, err := a.getUser(ctx, env.D)
			switch {
			case err != nil:
				proto(w, 503, "server_busy")
				return
			case u == nil:
				proto(w, 401, "unregistered")
				return
			}
			pubDER, _ := unb64(u.Pub)
			if !c.verifySig(pubDER) {
				proto(w, 401, "bad_signature")
				return
			}
			if ok, retry := a.rateDevice(u.ID); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				proto(w, 429, "rate_limited")
				return
			}
			c.Dev = u
			switch {
			case u.Banned:
				ae = aerr("banned", "This device has been blocked.")
			case route != "config" && a.sBool("maintenance", "enabled"):
				ae = aerr("maintenance", a.sStr("maintenance", "message"))
			default:
				a.touch(u, c.IP)
				data, ae = fn(ctx, c)
			}
			a.buf.Log("app", Obj{"u": u.ID, "ip": c.IP, "ts": now, "r": route})
		}
		out := Obj{"ok": ae == nil, "ts": nowMs()}
		if ae != nil {
			out["code"], out["msg"] = ae.Code, ae.Msg
		} else {
			out["data"] = data
		}
		pt, _ := json.Marshal(out)
		rn := randBytes(12)
		rct := newGCM(hkdfSHA256(shared, nonce, []byte("kantaap/v1/resp"), 32)).Seal(nil, rn, pt, []byte("KT1|resp|"+path+"|"+ts))
		writeJSON(w, 200, Obj{"n": b64(rn), "c": b64(rct)})
	}
}

func decodeBody(c *appCtx, dst any) *appErr {
	if err := json.Unmarshal(c.Body, dst); err != nil {
		return aerr("bad_request", "Invalid request")
	}
	return nil
}

// touch updates last-seen, IP index and the new/returning counters (cheap, buffered).
func (a *App) touch(u *User, ip string) {
	now, day := nowMs(), today()
	if now-u.LastSeen > 60000 {
		a.buf.Set("users/"+u.ID+"/lastSeen", now)
	}
	if u.IP != ip {
		a.buf.Set("users/"+u.ID+"/ip", ip)
		a.buf.Set("idx/ip/"+safeKey(ip)+"/"+u.ID, now)
	}
	if u.Day != day && a.firstSeenToday(u.ID, day) {
		a.buf.Set("users/"+u.ID+"/day", day)
		if dayOf(u.Created) != day {
			a.stat("old_users", 1)
			a.act(u.ID, "o", 1)
		}
	}
}

func (a *App) firstSeenToday(id, day string) bool {
	a.seen.mu.Lock()
	defer a.seen.mu.Unlock()
	if a.seen.day != day || a.seen.m == nil {
		a.seen.day, a.seen.m = day, map[string]bool{}
	}
	if a.seen.m[id] {
		return false
	}
	a.seen.m[id] = true
	return true
}

type daySeen struct {
	mu  sync.Mutex
	day string
	m   map[string]bool
}

// ---- challenge for key attestation (stateless: HMAC of an id) ----

func (a *App) hChallenge(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "auth") {
		return
	}
	ts := make([]byte, 8)
	binary.BigEndian.PutUint64(ts, uint64(nowMs()))
	cid := b64u(append(ts, randBytes(8)...))
	writeJSON(w, 200, Obj{"ok": true, "cid": cid, "challenge": b64(a.challengeFor(cid)), "serverTime": nowMs()})
}

func (a *App) challengeFor(cid string) []byte {
	return hmacSum(a.cfg.Secret, []byte("ch|"+cid))[:32]
}

func (a *App) challengeValid(cid string) ([]byte, bool) {
	raw, err := unb64u(cid)
	if err != nil || len(raw) != 16 {
		return nil, false
	}
	age := time.Since(time.UnixMilli(int64(binary.BigEndian.Uint64(raw[:8]))))
	if age < -time.Minute || age > 10*time.Minute {
		return nil, false
	}
	return a.challengeFor(cid), true
}
