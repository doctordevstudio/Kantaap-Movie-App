package main

import (
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
)

// cors lets only the configured landing-page origin call the public JSON endpoints.
func (a *App) cors(w http.ResponseWriter, r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" && o == strings.TrimRight(a.sStr("pages", "corsOrigin"), "/") {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Pages-Key")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return false
	}
	return true
}

func (a *App) pagesKeyOK(r *http.Request) bool {
	k := a.sStr("pages", "key")
	return k == "" || ctEq(r.Header.Get("X-Pages-Key"), k)
}

// hPage serves policy/support pages to your Cloudflare Worker. Edit them in the admin panel.
func (a *App) hPage(w http.ResponseWriter, r *http.Request) {
	if !a.cors(w, r) || !a.rateIP(w, r, "pub") {
		return
	}
	if !a.pagesKeyOK(r) {
		http.NotFound(w, r)
		return
	}
	slug := r.PathValue("slug")
	p, ok := dbGet[Obj](r.Context(), a.st, "res/pages/"+slug)
	if !reSlug.MatchString(slug) || !ok || !flag(p, "enabled") {
		jsonErr(w, 404, "page not found")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	if r.URL.Query().Get("format") == "html" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src https: data:; base-uri 'none'; frame-ancestors 'none'")
		_, _ = w.Write([]byte("<!doctype html><meta charset=utf-8><meta name=viewport content=\"width=device-width,initial-scale=1\"><title>" +
			html.EscapeString(str(p, "title")) + "</title><body style=\"font-family:system-ui;max-width:760px;margin:auto;padding:24px;line-height:1.6\">" + str(p, "html")))
		return
	}
	writeJSON(w, 200, Obj{"ok": true, "slug": slug, "title": p["title"], "html": p["html"], "updated": p["updatedAt"]})
}

// hLanding feeds the landing page (title, download link, FAQs, links).
func (a *App) hLanding(w http.ResponseWriter, r *http.Request) {
	if !a.cors(w, r) || !a.rateIP(w, r, "pub") {
		return
	}
	faqs := []Obj{}
	for _, f := range a.enabledRes(r.Context(), "faqs", nil) {
		faqs = append(faqs, Obj{"q": f["question"], "a": f["answer"]})
	}
	w.Header().Set("Cache-Control", "public, max-age=120")
	writeJSON(w, 200, Obj{"ok": true, "app": Obj{"name": a.sStr("app", "name"), "tagline": a.sStr("app", "tagline"), "version": a.sStr("app", "versionName"),
		"apkUrl": a.sStr("app", "apkUrl"), "madeBy": a.sStr("app", "madeBy")},
		"landing": a.sGroup("landing", false), "social": a.sGroup("social", false), "links": a.pageLinks(), "faqs": faqs})
}

// hVisit counts landing-page visitors. A visitor is counted as new only the first time.
func (a *App) hVisit(w http.ResponseWriter, r *http.Request) {
	if !a.cors(w, r) || !a.rateIP(w, r, "auth") {
		return
	}
	var in struct {
		FP   string `json:"fp"`
		Path string `json:"path"`
	}
	if !readJSON(w, r, 1024, &in) || len(in.FP) < 16 || len(in.FP) > 200 {
		jsonErr(w, 400, "bad request")
		return
	}
	fp := b64u(hmacSum(a.cfg.Secret, []byte("fp|"), []byte(in.FP)))[:32]
	isNew := false
	_ = a.st.CAS(r.Context(), "siteFp/"+fp, func(old json.RawMessage) (any, error) {
		if string(old) != "null" && string(old) != "" {
			isNew = false
			return nil, errNoWrite
		}
		isNew = true
		return nowMs(), nil
	})
	a.stat("site_visits", 1)
	if isNew {
		a.stat("site_new", 1)
	}
	a.buf.Log("site", Obj{"ts": nowMs(), "ip": a.clientIP(r), "fp": fp, "p": clip(in.Path, 100), "new": isNew})
	writeJSON(w, 200, Obj{"ok": true})
}

// ---------------- private ingest API (X-API-Key) ----------------

func (a *App) keyAuth(h func(http.ResponseWriter, *http.Request, actor, *Admin)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.rateIP(w, r, "auth") {
			return
		}
		key := r.Header.Get("X-API-Key")
		id, secret, ok := strings.Cut(strings.TrimPrefix(key, "kt_"), ".")
		if !ok || !strings.HasPrefix(key, "kt_") || !reID.MatchString(id) || secret == "" {
			jsonErr(w, 401, "invalid API key")
			return
		}
		rec, found := dbGet[apiKeyRec](r.Context(), a.st, "apikeys/"+id)
		if !found || !ctEq(rec.Hash, sha256Hex(secret)) {
			jsonErr(w, 401, "invalid API key")
			return
		}
		if ok, retry := a.rl.hit("key:"+id, 120, 60000, 0, 0); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			jsonErr(w, 429, "rate limited")
			return
		}
		ad := a.adminByID(r.Context(), rec.Admin)
		if ad == nil || ad.Revoked {
			jsonErr(w, 403, "the admin account behind this key is revoked")
			return
		}
		a.buf.Set("apikeys/"+id+"/lastUsed", nowMs())
		h(w, r, actor{ad.ID, ad.Role}, ad)
	}
}

func (a *App) ingestAudit(r *http.Request, ad *Admin, act, target string) {
	kind := "owner"
	if ad.Role != "owner" {
		kind = "admin"
	}
	a.buf.Log(kind, Obj{"ts": nowMs(), "admin": ad.Username, "aid": ad.ID, "act": act, "target": target, "detail": "via API key", "ip": a.clientIP(r), "fp": "api"})
}

func (a *App) hIngestStructure(w http.ResponseWriter, r *http.Request, who actor, ad *Admin) {
	a.hStructure(w, r, &Sess{Admin: ad})
}

func (a *App) hIngestList(w http.ResponseWriter, r *http.Request, who actor, ad *Admin) {
	a.hVideoList(w, r, &Sess{Admin: ad})
}

func (a *App) hIngestGet(w http.ResponseWriter, r *http.Request, who actor, ad *Admin) {
	a.hVideoGet(w, r, &Sess{Admin: ad})
}

func (a *App) hIngestSave(w http.ResponseWriter, r *http.Request, who actor, ad *Admin) {
	id := r.PathValue("id")
	var v Video
	if !readJSON(w, r, 1<<20, &v) {
		return
	}
	saved, err := a.saveVideo(r.Context(), who, id, &v)
	if err != nil {
		code := 400
		if errors.Is(err, errNotFound) {
			code = 404
		}
		jsonErr(w, code, err.Error())
		return
	}
	act := "video_add"
	if id != "" {
		act = "video_edit"
	}
	a.ingestAudit(r, ad, act, saved.ID)
	writeJSON(w, 200, Obj{"ok": true, "id": saved.ID, "video": saved})
}

func (a *App) hIngestDelete(w http.ResponseWriter, r *http.Request, who actor, ad *Admin) {
	if ad.Role != "owner" {
		jsonErr(w, 403, "only keys of the owner account can delete videos")
		return
	}
	if err := a.deleteVideo(r.Context(), r.PathValue("id")); err != nil {
		jsonErr(w, 404, "video not found")
		return
	}
	a.ingestAudit(r, ad, "video_delete", r.PathValue("id"))
	writeJSON(w, 200, Obj{"ok": true})
}

var _ = atomic.AddInt64
