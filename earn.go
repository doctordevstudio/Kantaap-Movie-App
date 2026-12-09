package main

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const earnCookie = "kt_es"

func (a *App) publicBase(r *http.Request) string {
	if a.cfg.APIHost != "" {
		return "https://" + a.cfg.APIHost
	}
	scheme := "http"
	if a.secure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (a *App) pickProvider(provs []Obj) Obj {
	switch a.sStr("shortener", "pickMode") {
	case "first":
		return provs[0]
	case "round":
		return provs[int(atomic.AddUint32(&a.rr, 1))%len(provs)]
	}
	total := 0
	for _, p := range provs {
		w := int(num(p, "weight"))
		if w < 1 {
			w = 1
		}
		total += w
	}
	n := int(randBytes(1)[0])<<8 | int(randBytes(1)[0])
	n %= total
	for _, p := range provs {
		w := int(num(p, "weight"))
		if w < 1 {
			w = 1
		}
		if n < w {
			return p
		}
		n -= w
	}
	return provs[0]
}

// earnStart creates a one-time shortener session (route earn/start).
func (a *App) earnStart(ctx context.Context, c *appCtx) (any, *appErr) {
	u := c.Dev
	if !a.sBool("shortener", "enabled") {
		return nil, aerr("earn_off", "Earning is unavailable right now.")
	}
	provs := a.enabledRes(ctx, "shorteners", nil)
	if len(provs) == 0 {
		return nil, aerr("no_provider", "Earning is not set up yet.")
	}
	day, now := today(), nowMs()
	limit, cool := a.sInt("credits", "earnDailyLimit"), int64(a.sInt("credits", "earnCooldownSec"))*1000
	var limErr *appErr
	err := a.st.CAS(ctx, "users/"+u.ID+"/earn", func(old json.RawMessage) (any, error) {
		limErr = nil
		var es EarnState
		if s := string(old); s != "null" && s != "" {
			_ = json.Unmarshal(old, &es)
		}
		if es.Day != day {
			es = EarnState{Day: day}
		}
		if limit > 0 && es.N >= limit {
			limErr = aerr("daily_limit", "You reached today's limit. Come back tomorrow.")
			return nil, errNoWrite
		}
		if cool > 0 && now-es.Last < cool {
			limErr = aerr("cooldown", "Please wait a minute before starting another one.")
			return nil, errNoWrite
		}
		es.N++
		es.Last = now
		return es, nil
	})
	if limErr != nil {
		return nil, limErr
	}
	if err != nil {
		return nil, aerr("server_busy", "Please try again.")
	}
	prov := a.pickProvider(provs)
	reward, minSec := a.sInt("credits", "earnReward"), a.sInt("credits", "earnMinSeconds")
	if v := int(num(prov, "reward")); v > 0 {
		reward = v
	}
	if v := int(num(prov, "minSeconds")); v > 0 {
		minSec = v
	}
	sid := pushID() + randHex(12)
	ss := EarnSess{ID: sid, Dev: u.ID, Created: now, Exp: now + int64(a.sInt("credits", "earnExpiryMin"))*60000, Status: "created",
		Tok: randHex(16), IP: c.IP, Prov: str(prov, "id"), Reward: int64(reward), Min: minSec}
	if err := a.st.Set(ctx, "ss/"+day+"/"+sid, ss); err != nil {
		return nil, aerr("server_busy", "Please try again.")
	}
	a.stat("ss_created", 1)
	a.pend.Store(sid, ss.Exp)
	return Obj{"url": a.publicBase(c.R) + "/earn/" + sid, "expiresAt": ss.Exp, "reward": reward}, nil
}

func ssPath(sid string) string { return "ss/" + dayOf(idTime(sid)) + "/" + sid }

func (a *App) loadSession(ctx context.Context, sid string, fresh bool) (*EarnSess, bool) {
	if !reID.MatchString(sid) || len(sid) < 30 {
		return nil, false
	}
	s := a.st
	if fresh {
		s = a.raw
	}
	ss, ok := dbGet[EarnSess](ctx, s, ssPath(sid))
	return &ss, ok
}

// finishSession moves a session to a final status once, and counts it.
func (a *App) finishSession(ctx context.Context, sid, status, result string) bool {
	won := false
	err := a.st.CAS(ctx, ssPath(sid), func(old json.RawMessage) (any, error) {
		won = false
		var ss EarnSess
		if string(old) == "null" || json.Unmarshal(old, &ss) != nil {
			return nil, errNoWrite
		}
		if ss.Status != "created" && ss.Status != "bound" {
			return nil, errNoWrite
		}
		ss.Status, ss.Result, ss.Done = status, result, nowMs()
		won = true
		return ss, nil
	})
	if err != nil || !won {
		return false
	}
	a.pend.Delete(sid)
	switch status {
	case "failed":
		a.statOn(dayOf(idTime(sid)), "ss_failed", 1)
	case "expired":
		a.statOn(dayOf(idTime(sid)), "ss_expired", 1)
	}
	return true
}

func (a *App) sweepSessions() {
	now := nowMs()
	a.pend.Range(func(k, v any) bool {
		if exp, ok := v.(int64); ok && now > exp {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			a.finishSession(ctx, k.(string), "expired", "expired")
			a.pend.Delete(k)
			cancel()
		}
		return true
	})
}

func (a *App) rebuildPending(ctx context.Context) {
	for _, d := range []string{today(), dayAdd(today(), -1)} {
		kvs, err := a.raw.Query(ctx, "ss/"+d, QueryOpts{})
		if err != nil {
			continue
		}
		for _, kv := range kvs {
			var ss EarnSess
			if json.Unmarshal(kv.Val, &ss) == nil && (ss.Status == "created" || ss.Status == "bound") {
				a.pend.Store(ss.ID, ss.Exp)
			}
		}
	}
}

// buildShortLink makes the provider link that finally redirects the user to our /callback.
func (a *App) buildShortLink(ctx context.Context, prov Obj, callback string) (string, error) {
	rep := strings.NewReplacer("{url}", callback, "{url_enc}", url.QueryEscape(callback),
		"{key}", url.QueryEscape(str(prov, "apiKey")), "{alias}", randHex(4))
	final := rep.Replace(str(prov, "url"))
	if !isHTTPURL(final) {
		return "", errors.New("provider URL template is invalid")
	}
	if str(prov, "mode") != "api" {
		return final, nil
	}
	to := time.Duration(a.sInt("shortener", "apiTimeoutSec")) * time.Second
	if to < 2*time.Second || to > 30*time.Second {
		to = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", final, nil)
	if err != nil {
		return "", err
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var v any
	if json.Unmarshal(body, &v) == nil {
		cur := v
		path := str(prov, "jsonPath")
		if path == "" {
			path = "shortenedUrl"
		}
		for _, key := range strings.Split(path, ".") {
			m, ok := cur.(map[string]any)
			if !ok {
				cur = nil
				break
			}
			cur = m[key]
		}
		if s, ok := cur.(string); ok && isHTTPURL(s) {
			return s, nil
		}
		return "", errors.New("shortener API did not return a link")
	}
	if s := strings.TrimSpace(string(body)); isHTTPURL(s) {
		return s, nil
	}
	return "", errors.New("shortener API returned an unexpected response")
}

// ---------------- web pages (served on the API host) ----------------

func (a *App) pageCSP(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
}

func cssColor(s, def string) string {
	if reColor.MatchString(s) {
		return s
	}
	return def
}

// shell renders the earn/result page. Strings are escaped; colours validated.
func (a *App) shell(w http.ResponseWriter, mode string, extra Obj) {
	g := a.sGroup("earnpage", false)
	bg1, bg2, ac := cssColor(str(g, "bgStart"), "#1A1530"), cssColor(str(g, "bgEnd"), "#0F0E14"), cssColor(str(g, "accent"), "#FFC21A")
	cfg := Obj{"mode": mode, "wait": g["animationSec"], "title": g["title"], "subtitle": g["subtitle"], "successTitle": g["successTitle"],
		"successText": g["successText"], "tooFastTitle": g["tooFastTitle"], "tooFastText": g["tooFastText"], "errorTitle": g["errorTitle"],
		"errorText": g["errorText"], "openApp": g["openAppLabel"], "deepLink": a.sStr("app", "deepLink"), "app": a.sStr("app", "name")}
	for k, v := range extra {
		cfg[k] = v
	}
	cj, _ := json.Marshal(cfg)
	cs := strings.ReplaceAll(string(cj), "<", "\\u003c")
	a.pageCSP(w)
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>` + html.EscapeString(a.sStr("app", "name")) + `</title><style>`)
	b.WriteString(`*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;color:#F4F2FA;background:linear-gradient(160deg,` + bg1 + `,` + bg2 + `)}`)
	b.WriteString(`main{width:min(92vw,420px);padding:34px 28px;text-align:center;border-radius:22px;background:rgba(255,255,255,.06);border:1px solid rgba(255,255,255,.12)}`)
	b.WriteString(`h1{font-size:1.35rem;margin:18px 0 8px}p{margin:0;color:#c9c4da;line-height:1.5}`)
	b.WriteString(`.clap{width:74px;height:74px;margin:0 auto;position:relative}.clap i{position:absolute;left:0;right:0;height:26px;border-radius:6px;background:repeating-linear-gradient(115deg,#111 0 12px,#f4f2fa 12px 24px);transform-origin:left bottom;animation:clap 1s ease-in-out infinite}`)
	b.WriteString(`.clap b{position:absolute;left:0;right:0;bottom:0;height:46px;border-radius:8px;background:` + ac + `}@keyframes clap{0%,100%{transform:rotate(0)}45%{transform:rotate(-24deg)}}`)
	b.WriteString(`.bar{height:4px;border-radius:4px;background:rgba(255,255,255,.14);margin-top:22px;overflow:hidden}.bar u{display:block;height:100%;width:0;background:` + ac + `;transition:width linear}`)
	b.WriteString(`a.btn{display:inline-block;margin-top:22px;padding:13px 26px;border-radius:12px;background:` + ac + `;color:#1A1500;font-weight:700;text-decoration:none}`)
	b.WriteString(`.ok h1{color:` + ac + `}@media(prefers-reduced-motion:reduce){.clap i{animation:none}}`)
	b.WriteString(`</style></head><body><main id="card"><div class="clap" aria-hidden="true"><i style="top:0"></i><b></b></div><h1 id="t"></h1><p id="s"></p><div id="x"></div></main>`)
	b.WriteString(`<script type="application/json" id="cfg">` + cs + `</script><script src="/s/fp.js"></script><script src="/s/page.js"></script></body></html>`)
	_, _ = w.Write([]byte(b.String()))
}

func (a *App) hEarnPage(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "pub") {
		return
	}
	sid := r.PathValue("sid")
	ss, ok := a.loadSession(r.Context(), sid, false)
	if !ok || nowMs() > ss.Exp || (ss.Status != "created" && ss.Status != "bound") {
		a.shell(w, "error", Obj{})
		return
	}
	a.shell(w, "earn", Obj{"sid": sid})
}

func (a *App) hEarnBind(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "auth") {
		return
	}
	ctx, sid := r.Context(), r.PathValue("sid")
	var in struct {
		FP string `json:"fp"`
	}
	if !readJSON(w, r, 2048, &in) || len(in.FP) < 16 || len(in.FP) > 200 {
		jsonErr(w, 400, "browser check failed")
		return
	}
	bfp := b64u(hmacSum(a.cfg.Secret, []byte("fp|"), []byte(in.FP)))[:32]
	ss, ok := a.loadSession(ctx, sid, true)
	if !ok || nowMs() > ss.Exp {
		jsonErr(w, 410, "expired")
		return
	}
	if ss.Status == "bound" && ss.BFP == bfp {
		writeJSON(w, 200, Obj{"ok": true, "url": ss.URL})
		return
	}
	if ss.Status != "created" {
		jsonErr(w, 410, "expired")
		return
	}
	u, _ := a.getUser(ctx, ss.Dev)
	if u == nil || u.Banned {
		jsonErr(w, 403, "blocked")
		return
	}
	// device <-> browser binding: more than N different browsers = permanent block
	over := false
	maxB := a.sInt("security", "maxBrowsers")
	_ = a.st.CAS(ctx, "users/"+u.ID+"/browsers", func(old json.RawMessage) (any, error) {
		var list []string
		if s := string(old); s != "null" && s != "" {
			_ = json.Unmarshal(old, &list)
		}
		for _, x := range list {
			if x == bfp {
				return nil, errNoWrite
			}
		}
		list = append(list, bfp)
		over = maxB > 0 && len(list) > maxB
		return list, nil
	})
	if over {
		_ = a.st.Update(ctx, "users/"+u.ID, Obj{"banned": true, "banReason": "device used with more than " + itoa(maxB) + " browsers"})
		a.finishSession(ctx, sid, "failed", "too_many_browsers")
		jsonErr(w, 403, "blocked")
		return
	}
	var prov Obj
	for _, p := range a.listRes(ctx, "shorteners") {
		if str(p, "id") == ss.Prov {
			prov = p
		}
	}
	if prov == nil {
		jsonErr(w, 500, "provider missing")
		return
	}
	link, err := a.buildShortLink(ctx, prov, a.publicBase(r)+"/callback?s="+sid+"&t="+ss.Tok)
	if err != nil {
		logf("shortener link failed: %v", err)
		jsonErr(w, 502, "could not create the link, go back and try again")
		return
	}
	ck := randHex(16)
	won := false
	err = a.st.CAS(ctx, ssPath(sid), func(old json.RawMessage) (any, error) {
		won = false
		var cur EarnSess
		if string(old) == "null" || json.Unmarshal(old, &cur) != nil || cur.Status != "created" {
			return nil, errNoWrite
		}
		cur.Status, cur.BFP, cur.BIP, cur.UA, cur.Bound = "bound", bfp, a.clientIP(r), clip(r.UserAgent(), 200), nowMs()
		cur.Ck, cur.URL = sha256Hex(ck), link
		won = true
		return cur, nil
	})
	if err != nil || !won {
		jsonErr(w, 409, "this link was already opened")
		return
	}
	a.buf.Set("idx/bfp/"+bfp+"/"+u.ID, nowMs())
	http.SetCookie(w, &http.Cookie{Name: earnCookie, Value: ck, Path: "/", MaxAge: 1800, HttpOnly: true, Secure: a.secure(r), SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, Obj{"ok": true, "url": link})
}

func (a *App) hCallbackPage(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "pub") {
		return
	}
	a.shell(w, "callback", Obj{"sid": r.URL.Query().Get("s"), "tok": r.URL.Query().Get("t")})
}

func (a *App) hCallbackVerify(w http.ResponseWriter, r *http.Request) {
	if !a.rateIP(w, r, "auth") {
		return
	}
	var in struct {
		S  string `json:"s"`
		T  string `json:"t"`
		FP string `json:"fp"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ctx := r.Context()
	reply := func(status string, extra Obj) {
		o := Obj{"ok": status == "ok", "status": status}
		for k, v := range extra {
			o[k] = v
		}
		writeJSON(w, 200, o)
	}
	ss, ok := a.loadSession(ctx, in.S, true)
	if !ok || !ctEq(ss.Tok, in.T) {
		reply("error", nil)
		return
	}
	if ss.Status == "verified" {
		reply("ok", Obj{"credits": ss.Reward, "again": true})
		return
	}
	if ss.Status != "bound" {
		reply("error", nil)
		return
	}
	if nowMs() > ss.Exp {
		a.finishSession(ctx, in.S, "expired", "expired")
		reply("error", nil)
		return
	}
	bfp := b64u(hmacSum(a.cfg.Secret, []byte("fp|"), []byte(in.FP)))[:32]
	ck, err := r.Cookie(earnCookie)
	switch {
	case err != nil || !ctEq(sha256Hex(ck.Value), ss.Ck):
		a.finishSession(ctx, in.S, "failed", "cookie_mismatch")
		reply("error", nil)
		return
	case !ctEq(bfp, ss.BFP):
		a.finishSession(ctx, in.S, "failed", "browser_mismatch")
		reply("error", nil)
		return
	case a.sBool("shortener", "strictIp") && a.clientIP(r) != ss.BIP:
		a.finishSession(ctx, in.S, "failed", "ip_mismatch")
		reply("error", nil)
		return
	case nowMs()-ss.Bound < int64(ss.Min)*1000:
		a.finishSession(ctx, in.S, "failed", "too_fast")
		reply("too_fast", nil)
		return
	}
	if u, _ := a.getUser(ctx, ss.Dev); u == nil || u.Banned {
		reply("error", nil)
		return
	}
	won := false
	err = a.st.CAS(ctx, ssPath(in.S), func(old json.RawMessage) (any, error) {
		won = false
		var cur EarnSess
		if string(old) == "null" || json.Unmarshal(old, &cur) != nil || cur.Status != "bound" {
			return nil, errNoWrite
		}
		cur.Status, cur.Result, cur.Done = "verified", "ok", nowMs()
		won = true
		return cur, nil
	})
	if err != nil || !won {
		reply("error", nil)
		return
	}
	a.pend.Delete(in.S)
	if _, err := a.adjustCredit(ctx, ss.Dev, ss.Reward, "earn", "shortener "+ss.Prov); err != nil {
		logf("earn credit failed for %s: %v", in.S, err)
		_ = a.st.Update(ctx, ssPath(in.S), Obj{"status": "bound", "result": nil, "done": nil})
		reply("error", nil)
		return
	}
	a.statOn(dayOf(idTime(in.S)), "ss_verified", 1)
	reply("ok", Obj{"credits": ss.Reward})
}
