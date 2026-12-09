package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tzOffset = 19800

var (
	reUser  = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,32}$`)
	reColor = regexp.MustCompile(`^#([0-9A-Fa-f]{3}|[0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})$`)
	reSlug  = regexp.MustCompile(`^[a-z0-9_]{2,40}$`)
	reUPI   = regexp.MustCompile(`^[A-Za-z0-9._-]{2,64}@[A-Za-z0-9]{2,32}$`)
	reID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	reDay   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Obj is a loosely typed JSON object used for admin-defined resources.
type Obj = map[string]any

func nowMs() int64 { return time.Now().UnixMilli() }

func localTime(ms int64) time.Time { return time.UnixMilli(ms).In(time.FixedZone("L", tzOffset)) }
func dayOf(ms int64) string        { return localTime(ms).Format("2006-01-02") }
func today() string                { return dayOf(nowMs()) }

func dayAdd(day string, n int) string {
	t, err := time.ParseInLocation("2006-01-02", day, time.FixedZone("L", tzOffset))
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format("2006-01-02")
}

func daysBetween(from, to string, max int) []string {
	out := []string{}
	for d := from; d <= to && len(out) < max; d = dayAdd(d, 1) {
		out = append(out, d)
	}
	return out
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
func randHex(n int) string { return hex.EncodeToString(randBytes(n)) }

// pushID is a time-ordered unique id (12 hex ms + 8 hex random).
func pushID() string { return fmt.Sprintf("%012x%s", nowMs(), randHex(4)) }

func idTime(id string) int64 {
	if len(id) < 12 {
		return 0
	}
	v, err := strconv.ParseInt(id[:12], 16, 64)
	if err != nil {
		return 0
	}
	return v
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func sha256Bytes(parts ...[]byte) []byte {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func hmacSum(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

func ctEq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func b64(b []byte) string  { return base64.StdEncoding.EncodeToString(b) }

func unb64u(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "=")) }

// unb64 accepts standard or url-safe base64, padded or not.
func unb64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if strings.ContainsAny(s, "-_") {
		return base64.RawURLEncoding.DecodeString(s)
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func safeKey(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			b[i] = '_'
		}
	}
	return string(b)
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ---- password hashing (PBKDF2-HMAC-SHA256, stdlib only) ----

func pbkdf2SHA256(pw, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, pw)
	hLen := prf.Size()
	n := (keyLen + hLen - 1) / hLen
	var dk []byte
	buf := make([]byte, 4)
	for block := 1; block <= n; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, uint32(block))
		prf.Write(buf)
		u := prf.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

const pwIter = 120000

func hashPassword(pw string) string {
	salt := randBytes(16)
	h := pbkdf2SHA256([]byte(pw), salt, pwIter, 32)
	return fmt.Sprintf("p1$%d$%s$%s", pwIter, b64u(salt), b64u(h))
}

func verifyPassword(pw, enc string) bool {
	p := strings.Split(enc, "$")
	if len(p) != 4 || p[0] != "p1" {
		return false
	}
	it, err := strconv.Atoi(p[1])
	if err != nil || it < 1000 || it > 5000000 {
		return false
	}
	salt, err1 := unb64u(p[2])
	want, err2 := unb64u(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got := pbkdf2SHA256([]byte(pw), salt, it, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ---- HKDF (RFC 5869) ----

func hkdfSHA256(secret, salt, info []byte, n int) []byte {
	ext := hmac.New(sha256.New, salt)
	ext.Write(secret)
	prk := ext.Sum(nil)
	var out, prev []byte
	for i := byte(1); len(out) < n; i++ {
		m := hmac.New(sha256.New, prk)
		m.Write(prev)
		m.Write(info)
		m.Write([]byte{i})
		prev = m.Sum(nil)
		out = append(out, prev...)
	}
	return out[:n]
}

// ---- TOTP (RFC 6238) ----

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() string { return b32.EncodeToString(randBytes(20)) }

func hotp(secret []byte, counter int64) string {
	m := hmac.New(sha1.New, secret)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(counter))
	m.Write(b[:])
	s := m.Sum(nil)
	o := s[len(s)-1] & 0x0f
	v := (uint32(s[o]&0x7f) << 24) | uint32(s[o+1])<<16 | uint32(s[o+2])<<8 | uint32(s[o+3])
	return fmt.Sprintf("%06d", v%1000000)
}

// checkTOTP accepts +-1 step and rejects reuse (step <= lastStep).
func checkTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return 0, false
	}
	step := now.Unix() / 30
	for d := int64(-1); d <= 1; d++ {
		s := step + d
		if s <= lastStep {
			continue
		}
		if ctEq(hotp(secret, s), code) {
			return s, true
		}
	}
	return 0, false
}

// ---- encryption at rest ----

func restKey(secret []byte) []byte {
	h := sha256.Sum256(append([]byte("kt-rest|"), secret...))
	return h[:]
}

func sealStr(secret []byte, s string) string {
	blk, _ := aes.NewCipher(restKey(secret))
	g, _ := cipher.NewGCM(blk)
	n := randBytes(g.NonceSize())
	return b64u(append(n, g.Seal(nil, n, []byte(s), nil)...))
}

func openStr(secret []byte, enc string) (string, error) {
	raw, err := unb64u(enc)
	if err != nil {
		return "", err
	}
	blk, _ := aes.NewCipher(restKey(secret))
	g, _ := cipher.NewGCM(blk)
	if len(raw) < g.NonceSize() {
		return "", errors.New("short ciphertext")
	}
	pt, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	return string(pt), err
}

// ---- HTTP helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, Obj{"ok": false, "error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, max int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		jsonErr(w, 400, "invalid JSON body")
		return false
	}
	return true
}

func str(o Obj, k string) string { s, _ := o[k].(string); return s }
func num(o Obj, k string) float64 {
	f, _ := o[k].(float64)
	return f
}
func flag(o Obj, k string) bool { b, _ := o[k].(bool); return b }

func itoa(n int) string { return strconv.Itoa(n) }
