package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	sessCookie = "kt_s"
	devCookie  = "kt_d"
)

var dummyHash = hashPassword("timing-equalizer-password")

type tokPayload struct {
	K string `json:"k"` // s = session, t = login ticket
	A string `json:"a"`
	E int64  `json:"e"`
	C string `json:"c,omitempty"`
	F string `json:"f"`
	U string `json:"u,omitempty"`
	S bool   `json:"s,omitempty"` // 2FA setup flow
}

type Sess struct {
	Admin *Admin
	CSRF  string
	FP    string
}

type banRec struct {
	TS     int64  `json:"ts"`
	IP     string `json:"ip"`
	Reason string `json:"reason"`
	FP     string `json:"fp,omitempty"`
	Dev    string `json:"dev,omitempty"`
}

type failRec struct {
	n int
	t int64
}

func (a *App) mint(p tokPayload) string {
	b, _ := json.Marshal(p)
	enc := b64u(b)
	return enc + "." + b64u(hmacSum(a.cfg.Secret, []byte("tok|"), []byte(enc)))
}

func (a *App) readTok(tok string) (tokPayload, bool) {
	var p tokPayload
	i := strings.IndexByte(tok, '.')
	if i < 0 {
		return p, false
	}
	enc, sig := tok[:i], tok[i+1:]
	if !ctEq(sig, b64u(hmacSum(a.cfg.Secret, []byte("tok|"), []byte(enc)))) {
		return p, false
	}
	b, err := unb64u(enc)
	if err != nil || json.Unmarshal(b, &p) != nil || p.E < time.Now().Unix() {
		return p, false
	}
	return p, true
}

// fpKey turns the browser-reported fingerprint into a keyed hash. The raw value is never stored.
func (a *App) fpKey(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("X-Browser-FP"))
	if len(raw) < 16 || len(raw) > 200 {
		return ""
	}
	return b64u(hmacSum(a.cfg.Secret, []byte("fp|"), []byte(raw)))[:32]
}

func (a *App) devID(r *http.Request) string {
	if c, err := r.Cookie(devCookie); err == nil && reID.MatchString(c.Value) {
		return c.Value
	}
	return ""
}

func (a *App) ensureDev(w http.ResponseWriter, r *http.Request) {
	if a.devID(r) != "" {
		return
	}
	http.SetCookie(w, &http.Cookie{Name: devCookie, Value: randHex(16), Path: "/", MaxAge: 31536000,
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteStrictMode})
}

func (a *App) isAdminBanned(r *http.Request, fp string) bool {
	a.banMu.RLock()
	defer a.banMu.RUnlock()
	if fp != "" {
		if _, ok := a.banned["fp_"+fp]; ok {
			return true
		}
	}
	if d := a.devID(r); d != "" {
		if _, ok := a.banned["dev_"+d]; ok {
			return true
		}
	}
	return false
}

func (a *App) banAdminClient(ctx context.Context, r *http.Request, fp, reason string) {
	rec := banRec{TS: nowMs(), IP: a.clientIP(r), Reason: reason, FP: fp, Dev: a.devID(r)}
	keys := []string{}
	if fp != "" {
		keys = append(keys, "fp_"+fp)
	}
	if rec.Dev != "" {
		keys = append(keys, "dev_"+rec.Dev)
	}
	a.banMu.Lock()
	for _, k := range keys {
		a.banned[k] = rec
	}
	a.banMu.Unlock()
	for _, k := range keys {
		_ = a.st.Set(ctx, "bans/admin/"+k, rec)
	}
}

func (a *App) addFail(key string) int {
	a.failMu.Lock()
	defer a.failMu.Unlock()
	now := nowMs()
	f := a.fails[key]
	if f == nil || now-f.t > 30*60000 {
		f = &failRec{}
		a.fails[key] = f
	}
	f.n++
	f.t = now
	return f.n
}

func (a *App) clearFail(key string) {
	a.failMu.Lock()
	delete(a.fails, key)
	a.failMu.Unlock()
}

// panelLog records login activity. Passwords are never stored: only the length and a keyed hash
// (so repeated guesses can be recognised without exposing what was typed).
func (a *App) panelLog(r *http.Request, fp, kind, user, pw string) {
	rec := Obj{"ts": nowMs(), "ip": a.clientIP(r), "fp": fp, "dev": a.devID(r), "ua": clip(r.UserAgent(), 200),
		"user": clip(user, 64), "kind": kind}
	if pw != "" {
		rec["pwLen"] = len(pw)
		rec["pwHash"] = b64u(hmacSum(a.cfg.Secret, []byte("pw|"), []byte(pw)))[:10]
	}
	a.buf.Log("panel", rec)
}

func (a *App) audit(r *http.Request, s *Sess, action, target, detail string) {
	kind := "owner"
	if s.Admin.Role != "owner" {
		kind = "admin"
	}
	a.buf.Log(kind, Obj{"ts": nowMs(), "admin": s.Admin.Username, "aid": s.Admin.ID, "act": action,
		"target": clip(target, 120), "detail": clip(detail, 400), "ip": a.clientIP(r), "fp": s.FP})
}

func (a *App) adminByID(ctx context.Context, id string) *Admin {
	if !reID.MatchString(id) {
		return nil
	}
	ad, ok := dbGet[Admin](ctx, a.st, "admins/"+id)
	if !ok {
		return nil
	}
	return &ad
}

func (a *App) adminByName(ctx context.Context, name string) *Admin {
	id, ok := dbGet[string](ctx, a.st, "adminNames/"+safeKey(strings.ToLower(name)))
	if !ok {
		return nil
	}
	ad := a.adminByID(ctx, id)
	if ad == nil || !strings.EqualFold(ad.Username, name) {
		return nil
	}
	return ad
}

func (a *App) createAdmin(ctx context.Context, username, password, role, by string) (*Admin, error) {
	if !reUser.MatchString(username) {
		return nil, errors.New("username must be 3-32 characters: letters, digits, . _ -")
	}
	if len(password) < 10 {
		return nil, errors.New("password must be at least 10 characters")
	}
	if a.adminByName(ctx, username) != nil {
		return nil, errors.New("username already exists")
	}
	ad := &Admin{ID: randHex(8), Username: username, PassHash: hashPassword(password), Role: role, Created: nowMs(), CreatedBy: by}
	if err := a.st.Set(ctx, "admins/"+ad.ID, ad); err != nil {
		return nil, err
	}
	if err := a.st.Set(ctx, "adminNames/"+safeKey(strings.ToLower(username)), ad.ID); err != nil {
		return nil, err
	}
	return ad, nil
}

func (a *App) bootstrapOwner(ctx context.Context) {
	kvs, err := a.raw.Query(ctx, "admins", QueryOpts{First: 1})
	if err != nil || len(kvs) > 0 {
		return
	}
	if a.cfg.OwnerUser == "" || a.cfg.OwnerPass == "" {
		logf("No admin exists yet. Set OWNER_USERNAME and OWNER_PASSWORD (min 10 chars) and restart to create the owner account.")
		return
	}
	if _, err := a.createAdmin(ctx, a.cfg.OwnerUser, a.cfg.OwnerPass, "owner", "system"); err != nil {
		logf("owner bootstrap failed: %v", err)
		return
	}
	logf("Owner account %q created. You will set up 2FA at first login. Remove OWNER_PASSWORD from the environment now.", a.cfg.OwnerUser)
}

// ---------------- middleware ----------------

func (a *App) session(r *http.Request) (*Sess, bool) {
	c, err := r.Cookie(sessCookie)
	if err != nil {
		return nil, false
	}
	p, ok := a.readTok(c.Value)
	if !ok || p.K != "s" {
		return nil, false
	}
	fp := a.fpKey(r)
	if fp == "" || !ctEq(p.F, fp) || !ctEq(p.U, sha256Hex(r.UserAgent())[:16]) {
		return nil, false
	}
	ad := a.adminByID(r.Context(), p.A)
	if ad == nil || ad.Revoked {
		return nil, false
	}
	return &Sess{Admin: ad, CSRF: p.C, FP: fp}, true
}

// adm wraps an admin API handler: ban check, rate limit, session, CSRF and role.
func (a *App) adm(ownerOnly bool, h func(http.ResponseWriter, *http.Request, *Sess)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fp := a.fpKey(r)
		if a.isAdminBanned(r, fp) {
			http.NotFound(w, r)
			return
		}
		if !a.rateIP(w, r, "admin") {
			return
		}
		s, ok := a.session(r)
		if !ok {
			jsonErr(w, 401, "login required")
			return
		}
		if r.Method != http.MethodGet && !ctEq(r.Header.Get("X-CSRF"), s.CSRF) {
			jsonErr(w, 403, "bad CSRF token, reload the page")
			return
		}
		if ownerOnly && s.Admin.Role != "owner" {
			jsonErr(w, 403, "owner only")
			return
		}
		h(w, r, s)
	}
}

// ---------------- handlers ----------------

func (a *App) hIndex(w http.ResponseWriter, r *http.Request) {
	if a.isAdminBanned(r, "") {
		http.NotFound(w, r)
		return
	}
	if b, _ := a.rl.isBanned("adminip:" + a.clientIP(r)); b {
		http.NotFound(w, r)
		return
	}
	a.ensureDev(w, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(indexHTML)
}

func (a *App) hSession(w http.ResponseWriter, r *http.Request) {
	fp := a.fpKey(r)
	if fp == "" {
		jsonErr(w, 400, "browser check failed")
		return
	}
	if a.isAdminBanned(r, fp) {
		http.NotFound(w, r)
		return
	}
	ts := Obj{"enabled": a.sBool("turnstile", "enabled"), "siteKey": a.sStr("turnstile", "siteKey")}
	if s, ok := a.session(r); ok {
		writeJSON(w, 200, Obj{"ok": true, "state": "ok", "csrf": s.CSRF, "user": s.Admin.Username, "role": s.Admin.Role, "id": s.Admin.ID, "turnstile": ts})
		return
	}
	writeJSON(w, 200, Obj{"ok": true, "state": "anon", "turnstile": ts, "appName": a.sStr("app", "name")})
}

func (a *App) hLogin(w http.ResponseWriter, r *http.Request) {
	ip, fp := a.clientIP(r), a.fpKey(r)
	if fp == "" {
		jsonErr(w, 400, "browser check failed")
		return
	}
	if a.isAdminBanned(r, fp) {
		http.NotFound(w, r)
		return
	}
	if !a.rateIP(w, r, "auth") {
		return
	}
	if b, _ := a.rl.isBanned("adminip:" + ip); b {
		jsonErr(w, 429, "too many attempts, try again later")
		return
	}
	var in struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		Turnstile string `json:"turnstile"`
	}
	if !readJSON(w, r, 4096, &in) {
		return
	}
	if ok, _ := a.rl.hit("adminbf:"+ip, 10, 300000, 0, 0); !ok {
		a.panelLog(r, fp, "brute_force", in.Username, in.Password)
	}
	if !a.turnstileOK(r.Context(), in.Turnstile, ip) {
		a.panelLog(r, fp, "turnstile_failed", in.Username, "")
		jsonErr(w, 403, "browser verification failed, reload and try again")
		return
	}
	ad := a.adminByName(r.Context(), in.Username)
	okPw := false
	if ad != nil && !ad.Revoked {
		okPw = verifyPassword(in.Password, ad.PassHash)
	} else {
		verifyPassword(in.Password, dummyHash)
	}
	if !okPw {
		a.loginFailed(w, r, fp, in.Username, in.Password, "bad_password")
		return
	}
	a.panelLog(r, fp, "password_ok", ad.Username, "")
	next := "totp"
	if !ad.TotpOn {
		next = "setup"
	}
	ticket := a.mint(tokPayload{K: "t", A: ad.ID, E: time.Now().Add(5 * time.Minute).Unix(), F: fp, S: !ad.TotpOn})
	writeJSON(w, 200, Obj{"ok": true, "next": next, "ticket": ticket})
}

func (a *App) loginFailed(w http.ResponseWriter, r *http.Request, fp, user, pw, kind string) {
	ip := a.clientIP(r)
	n := a.addFail("fp:" + fp)
	ni := a.addFail("ip:" + ip)
	a.panelLog(r, fp, kind, user, pw)
	if ni >= 6 {
		a.rl.banUntil("adminip:"+ip, nowMs()+30*60000)
		a.panelLog(r, fp, "ip_locked", user, "")
	}
	if n >= 3 {
		a.banAdminClient(r.Context(), r, fp, "3 failed login attempts")
		a.panelLog(r, fp, "fingerprint_banned", user, "")
		http.NotFound(w, r)
		return
	}
	jsonErr(w, 401, fmt.Sprintf("Invalid credentials (%d of 3 attempts used)", n))
}

func (a *App) ticketAdmin(w http.ResponseWriter, r *http.Request, ticket string) (*Admin, tokPayload, string, bool) {
	fp := a.fpKey(r)
	p, ok := a.readTok(ticket)
	if fp == "" || !ok || p.K != "t" || !ctEq(p.F, fp) {
		jsonErr(w, 401, "login expired, start again")
		return nil, p, fp, false
	}
	if a.isAdminBanned(r, fp) {
		http.NotFound(w, r)
		return nil, p, fp, false
	}
	ad := a.adminByID(r.Context(), p.A)
	if ad == nil || ad.Revoked {
		jsonErr(w, 401, "login expired, start again")
		return nil, p, fp, false
	}
	return ad, p, fp, true
}

func (a *App) hTwoFASetup(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "auth") {
		return
	}
	var in struct {
		Ticket string `json:"ticket"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ad, p, _, ok := a.ticketAdmin(w, r, in.Ticket)
	if !ok {
		return
	}
	if !p.S || ad.TotpOn {
		jsonErr(w, 400, "2FA is already enabled")
		return
	}
	secret := newTOTPSecret()
	if err := a.st.Update(r.Context(), "admins/"+ad.ID, Obj{"totpEnc": sealStr(a.cfg.Secret, secret)}); err != nil {
		jsonErr(w, 500, "could not save, try again")
		return
	}
	issuer := a.sStr("app", "name")
	uri := fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s&algorithm=SHA1&digits=6&period=30",
		url.PathEscape(issuer), url.PathEscape(ad.Username), secret, url.QueryEscape(issuer))
	writeJSON(w, 200, Obj{"ok": true, "secret": secret, "uri": uri})
}

func (a *App) hLoginVerify(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "auth") {
		return
	}
	var in struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ad, _, fp, ok := a.ticketAdmin(w, r, in.Ticket)
	if !ok {
		return
	}
	if ad.TotpEnc == "" {
		jsonErr(w, 400, "start 2FA setup first")
		return
	}
	secretB32, err := openStr(a.cfg.Secret, ad.TotpEnc)
	raw, err2 := b32.DecodeString(secretB32)
	if err != nil || err2 != nil {
		jsonErr(w, 500, "2FA secret unreadable, ask the owner to reset 2FA")
		return
	}
	step, good := checkTOTP(raw, in.Code, time.Now(), ad.LastStep)
	if !good {
		a.loginFailed(w, r, fp, ad.Username, "", "bad_totp")
		return
	}
	if err := a.st.Update(r.Context(), "admins/"+ad.ID, Obj{"lastStep": step, "lastLogin": nowMs(), "totpOn": true}); err != nil {
		jsonErr(w, 500, "could not save, try again")
		return
	}
	a.clearFail("fp:" + fp)
	a.clearFail("ip:" + a.clientIP(r))
	csrf := randHex(16)
	tok := a.mint(tokPayload{K: "s", A: ad.ID, E: time.Now().Add(60 * time.Minute).Unix(), C: csrf, F: fp, U: sha256Hex(r.UserAgent())[:16]})
	http.SetCookie(w, &http.Cookie{Name: sessCookie, Value: tok, Path: "/admin", MaxAge: 3600,
		HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteStrictMode})
	a.panelLog(r, fp, "login_ok", ad.Username, "")
	writeJSON(w, 200, Obj{"ok": true, "csrf": csrf, "user": ad.Username, "role": ad.Role, "id": ad.ID})
}

func (a *App) hLogout(w http.ResponseWriter, r *http.Request, s *Sess) {
	http.SetCookie(w, &http.Cookie{Name: sessCookie, Value: "", Path: "/admin", MaxAge: -1, HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteStrictMode})
	a.panelLog(r, s.FP, "logout", s.Admin.Username, "")
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hChangePw(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if !readJSON(w, r, 4096, &in) {
		return
	}
	if !verifyPassword(in.Old, s.Admin.PassHash) {
		jsonErr(w, 400, "current password is wrong")
		return
	}
	if len(in.New) < 10 || in.New == in.Old {
		jsonErr(w, 400, "new password must be different and at least 10 characters")
		return
	}
	if err := a.st.Update(r.Context(), "admins/"+s.Admin.ID, Obj{"passHash": hashPassword(in.New)}); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "change_password", s.Admin.Username, "")
	writeJSON(w, 200, Obj{"ok": true})
}
