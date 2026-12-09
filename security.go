package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type rlEnt struct {
	start int64
	n     int
	viol  int
}

// limiter is a fixed-window rate limiter with automatic bans after repeated violations.
type limiter struct {
	mu    sync.Mutex
	m     map[string]*rlEnt
	bans  map[string]int64
	onBan func(key string, until int64)
}

func newLimiter() *limiter {
	l := &limiter{m: map[string]*rlEnt{}, bans: map[string]int64{}}
	go func() {
		for range time.Tick(time.Minute) {
			now := nowMs()
			l.mu.Lock()
			for k, e := range l.m {
				if now-e.start > 600000 {
					delete(l.m, k)
				}
			}
			for k, u := range l.bans {
				if now > u {
					delete(l.bans, k)
				}
			}
			l.mu.Unlock()
		}
	}()
	return l
}

func (l *limiter) hit(key string, max int, winMs int64, banAfter int, banMs int64) (bool, int) {
	now := nowMs()
	var banned int64
	l.mu.Lock()
	if until, ok := l.bans[key]; ok {
		if now < until {
			l.mu.Unlock()
			return false, int((until-now)/1000) + 1
		}
		delete(l.bans, key)
	}
	e := l.m[key]
	if e == nil {
		e = &rlEnt{start: now}
		l.m[key] = e
	} else if now-e.start >= winMs {
		if e.n <= max {
			e.viol = 0
		}
		e.start, e.n = now, 0
	}
	e.n++
	ok, retry := true, 0
	if e.n > max {
		ok = false
		if e.n == max+1 {
			e.viol++
		}
		retry = int((e.start+winMs-now)/1000) + 1
		if banAfter > 0 && e.viol >= banAfter {
			banned = now + banMs
			l.bans[key] = banned
			e.viol = 0
			retry = int(banMs / 1000)
		}
	}
	cb := l.onBan
	l.mu.Unlock()
	if banned > 0 && cb != nil {
		cb(key, banned)
	}
	return ok, retry
}

func (l *limiter) banUntil(key string, until int64) {
	l.mu.Lock()
	l.bans[key] = until
	l.mu.Unlock()
}

func (l *limiter) isBanned(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if until, ok := l.bans[key]; ok {
		if now := nowMs(); now < until {
			return true, int((until-now)/1000) + 1
		}
		delete(l.bans, key)
	}
	return false, 0
}

func (l *limiter) unban(key string) {
	l.mu.Lock()
	delete(l.bans, key)
	delete(l.m, key)
	l.mu.Unlock()
}

func (l *limiter) list() map[string]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]int64{}
	now := nowMs()
	for k, u := range l.bans {
		if u > now {
			out[k] = u
		}
	}
	return out
}

// nonceCache rejects replayed requests inside the allowed clock-skew window.
type nonceCache struct {
	mu sync.Mutex
	m  map[string]int64
}

func (n *nonceCache) seen(key string, ttlMs int64) bool {
	now := nowMs()
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.m == nil {
		n.m = map[string]int64{}
	}
	if len(n.m) > 200000 {
		for k, e := range n.m {
			if e < now {
				delete(n.m, k)
			}
		}
		if len(n.m) > 200000 {
			n.m = map[string]int64{}
		}
	}
	if e, ok := n.m[key]; ok && e > now {
		return true
	}
	n.m[key] = now + ttlMs
	return false
}

// clientIP: behind Cloudflare the real IP is in CF-Connecting-IP. The origin must only accept
// Cloudflare traffic (ORIGIN_SECRET) or this header could be forged.
func (a *App) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		if v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); v != "" && net.ParseIP(v) != nil {
			return v
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func (a *App) secure(r *http.Request) bool {
	return a.cfg.Prod || r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (a *App) rateWindow() int64 {
	w := int64(a.sInt("rate", "windowSec")) * 1000
	if w < 1000 {
		w = 60000
	}
	return w
}

func (a *App) banMs() int64 { return int64(a.sInt("rate", "banMinutes")) * 60000 }

// rateIP applies the per-IP limit for a class: "app" | "auth" | "admin" | "pub".
// Returns false (and writes a 429) when the caller must stop.
func (a *App) rateIP(w http.ResponseWriter, r *http.Request, class string) bool {
	ip := a.clientIP(r)
	if b, retry := a.rl.isBanned("ip:" + ip); b {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeJSON(w, 429, Obj{"ok": false, "error": "rate_limited", "retry": retry})
		return false
	}
	key, max := "ip:"+ip, a.sInt("rate", "maxPerIP")
	if class == "auth" {
		key, max = "ipauth:"+ip, a.sInt("rate", "authPerIP")
	}
	ok, retry := a.rl.hit(key, max, a.rateWindow(), a.sInt("rate", "banAfterViolations"), a.banMs())
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeJSON(w, 429, Obj{"ok": false, "error": "rate_limited", "retry": retry})
		return false
	}
	return true
}

// rateDevice limits one device id; returns retry seconds when blocked.
func (a *App) rateDevice(id string) (bool, int) {
	return a.rl.hit("dev:"+id, a.sInt("rate", "maxPerDevice"), a.rateWindow(), a.sInt("rate", "banAfterViolations"), a.banMs())
}

func (a *App) onRateBan(key string, until int64) {
	if strings.HasPrefix(key, "ipauth:") {
		a.rl.banUntil("ip:"+strings.TrimPrefix(key, "ipauth:"), until)
	}
	a.buf.Set("bans/rl/"+safeKey(key), Obj{"key": key, "until": until, "ts": nowMs()})
}

// turnstileOK verifies a Cloudflare Turnstile token (only when enabled in Settings).
func (a *App) turnstileOK(ctx context.Context, token, ip string) bool {
	if !a.sBool("turnstile", "enabled") {
		return true
	}
	secret := a.sStr("turnstile", "secretKey")
	if secret == "" || token == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	form := url.Values{"secret": {secret}, "response": {token}, "remoteip": {ip}}
	req, err := http.NewRequestWithContext(ctx, "POST", a.cfg.TurnstileURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	var out struct {
		Success bool `json:"success"`
	}
	return json.Unmarshal(b, &out) == nil && out.Success
}
