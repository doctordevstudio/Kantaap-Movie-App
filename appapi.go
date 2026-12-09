package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (a *App) pageSize() int {
	if n := a.sInt("app", "pageSize"); n >= 5 && n <= 50 {
		return n
	}
	return 20
}

func nextVal(n int) any {
	if n < 0 {
		return nil
	}
	return n
}

type filtersIn struct {
	Tags []string `json:"tags"`
	Year int      `json:"year"`
	Type string   `json:"type"`
}

func (f filtersIn) opts() fOpts {
	t := f.Tags
	if len(t) > 10 {
		t = t[:10]
	}
	return fOpts{Tags: t, Year: f.Year, Type: f.Type}
}

func (a *App) balance(ctx context.Context, id string) int64 {
	f, _ := dbGet[float64](ctx, a.raw, "users/"+id+"/credit")
	return int64(f)
}

func (a *App) scopeOK(ctx context.Context, scope string) bool {
	if scope == "home" {
		return true
	}
	if !reID.MatchString(scope) {
		return false
	}
	c, ok := dbGet[Obj](ctx, a.st, "res/categories/"+scope)
	return ok && flag(c, "enabled")
}

func (a *App) enabledRes(ctx context.Context, name string, keep func(Obj) bool) []Obj {
	out := []Obj{}
	for _, o := range a.listRes(ctx, name) {
		if flag(o, "enabled") && (keep == nil || keep(o)) {
			out = append(out, o)
		}
	}
	return out
}

func pick(o Obj, keys ...string) Obj {
	out := Obj{}
	for _, k := range keys {
		out[k] = o[k]
	}
	return out
}

func (a *App) tabsOf(ctx context.Context, scope string) []Obj {
	tabs := a.enabledRes(ctx, "tabs", func(t Obj) bool { return str(t, "scope") == scope })
	out := make([]Obj, 0, len(tabs))
	for _, t := range tabs {
		out = append(out, Obj{"id": t["id"], "name": t["name"], "type": t["type"], "filters": flag(t, "filters") && a.sBool("features", "filters")})
	}
	return out
}

// tabContent builds the screen of one tab: sections (horizontal rows and one optional vertical grid),
// or a plain grid when the tab (or category) has no sections.
func (a *App) tabContent(ctx context.Context, scope, tab string, f fOpts) Obj {
	ps := a.pageSize()
	secs := a.enabledRes(ctx, "sections", func(s Obj) bool { return tab != "" && str(s, "tab") == tab })
	tags := a.tagsFor(scope, tab)
	if len(secs) == 0 {
		pg, next := paginate(a.tabItems(scope, tab, f), 0, ps)
		return Obj{"mode": "grid", "grid": Obj{"items": cards(pg), "next": nextVal(next)}, "filterTags": tags}
	}
	out := []Obj{}
	for _, sec := range secs {
		items := a.sectionItems(sec, f)
		if len(items) == 0 {
			continue
		}
		row := Obj{"id": sec["id"], "title": sec["title"], "kind": sec["kind"], "layout": str(sec, "layout")}
		if str(sec, "layout") == "vertical" {
			pg, next := paginate(items, 0, ps)
			row["items"], row["next"], row["seeAll"] = cards(pg), nextVal(next), false
		} else {
			lim := int(num(sec, "limit"))
			if lim < 1 {
				lim = a.sInt("app", "sectionPreview")
			}
			pg, _ := paginate(items, 0, lim)
			row["items"], row["seeAll"] = cards(pg), len(items) > len(pg)
		}
		out = append(out, row)
	}
	return Obj{"mode": "sections", "sections": out, "filterTags": tags}
}

// ---------------- registration ----------------

type regReq struct {
	Pub   string   `json:"pub"`
	Chain []string `json:"chain"`
	CID   string   `json:"cid"`
	HW    string   `json:"hw"`
	Pkg   string   `json:"pkg"`
	Ver   int      `json:"ver"`
	Model string   `json:"model"`
}

func (a *App) appRegister(ctx context.Context, c *appCtx) (any, *appErr) {
	var in regReq
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	pubDER, err := unb64(in.Pub)
	if err != nil {
		return nil, aerr("bad_request", "Invalid device key")
	}
	if _, err := parseECPub(pubDER); err != nil {
		return nil, aerr("bad_request", "Invalid device key")
	}
	if !c.verifySig(pubDER) {
		return nil, aerr("bad_signature", "Signature check failed")
	}
	if len(in.HW) < 16 || len(in.HW) > 200 {
		return nil, aerr("bad_request", "Invalid device data")
	}
	flags := []string{}
	if mode := a.sStr("security", "attestMode"); mode != "off" {
		var verr error
		if chal, ok := c.challenge(a, in.CID); !ok {
			verr = errors.New("challenge expired")
		} else {
			chain := [][]byte{}
			for _, s := range in.Chain {
				if b, err := unb64(s); err == nil {
					chain = append(chain, b)
				}
			}
			_, verr = a.verifyAttestation(chain, chal, pubDER)
		}
		if verr != nil {
			a.buf.Log("app", Obj{"u": "-", "ip": c.IP, "ts": nowMs(), "r": "attest_fail", "m": clip(verr.Error(), 100)})
			if mode == "enforce" {
				return nil, aerr("attest_failed", "This app build could not be verified. Install the official app.")
			}
			flags = append(flags, "attest:"+clip(verr.Error(), 60))
		}
	}
	hwKey := sha256Hex("hw|" + in.HW)[:32]
	if ex, _ := dbGet[string](ctx, a.st, "idx/hw/"+hwKey); ex == "" {
		if ok, _ := a.rl.hit("newdev:"+c.IP, a.sInt("security", "maxNewPerIP"), 86400000, 0, 0); !ok {
			return nil, aerr("too_many_devices", "Too many new devices from this network today.")
		}
	}
	newID := "d" + randHex(9)
	winner := ""
	err = a.st.CAS(ctx, "idx/hw/"+hwKey, func(old json.RawMessage) (any, error) {
		var cur string
		if s := string(old); s != "null" && s != "" {
			_ = json.Unmarshal(old, &cur)
		}
		if cur != "" {
			winner = cur
			return nil, errNoWrite
		}
		winner = newID
		return newID, nil
	})
	if err != nil {
		return nil, aerr("server_busy", "Please try again")
	}
	var u *User
	if winner != newID {
		u, _ = a.getUser(ctx, winner)
		if u == nil {
			winner = newID
			_ = a.st.Set(ctx, "idx/hw/"+hwKey, newID)
		}
	}
	now := nowMs()
	if winner == newID {
		nu := User{ID: newID, HW: hwKey, Pub: in.Pub, Credit: int64(a.sInt("credits", "welcomeBonus")), Created: now, LastSeen: now,
			IP: c.IP, Day: today(), Ver: in.Ver, Pkg: clip(in.Pkg, 80), Model: clip(in.Model, 60), Flags: flags}
		if err := a.st.Set(ctx, "users/"+newID, nu); err != nil {
			return nil, aerr("server_busy", "Please try again")
		}
		a.stat("new_users", 1)
		a.act(newID, "n", 1)
		a.buf.Set("idx/ip/"+safeKey(c.IP)+"/"+newID, now)
		return Obj{"deviceId": newID, "serverTime": now, "new": true}, nil
	}
	if u.Banned {
		return nil, aerr("banned", "This device has been blocked.")
	}
	if u.Pub != in.Pub {
		upd := Obj{"pub": in.Pub, "rebinds": u.Rebinds + 1}
		if u.Rebinds+1 > a.sInt("security", "maxRebinds") {
			upd["flags"] = append(u.Flags, "many_rebinds")
		}
		_ = a.st.Update(ctx, "users/"+u.ID, upd)
	}
	return Obj{"deviceId": u.ID, "serverTime": now, "new": false}, nil
}

func (c *appCtx) challenge(a *App, cid string) ([]byte, bool) { return a.challengeValid(cid) }

// ---------------- bootstrap config ----------------

func (a *App) appConfig(ctx context.Context, c *appCtx) (any, *appErr) {
	u := c.Dev
	var in struct {
		Ver int `json:"ver"`
	}
	_ = json.Unmarshal(c.Body, &in)
	if in.Ver > 0 && in.Ver != u.Ver {
		a.buf.Set("users/"+u.ID+"/ver", in.Ver)
	}
	out := Obj{"serverTime": nowMs(), "deviceId": u.ID,
		"maintenance": Obj{"enabled": a.sBool("maintenance", "enabled"), "message": a.sStr("maintenance", "message"), "telegramUrl": a.sStr("maintenance", "telegramUrl")}}
	if a.sBool("maintenance", "enabled") {
		return out, nil
	}
	upEnabled := a.sBool("update", "enabled")
	show := upEnabled && in.Ver > 0 && in.Ver < a.sInt("update", "versionCode")
	force := upEnabled && in.Ver > 0 && (in.Ver < a.sInt("update", "minVersionCode") || (show && a.sBool("update", "force")))
	out["update"] = Obj{"show": show || force, "force": force, "versionName": a.sStr("update", "versionName"), "url": a.sStr("update", "url")}
	if a.sBool("forced", "enabled") {
		out["forced"] = a.sGroup("forced", false)
	}
	out["settings"] = a.publicSettings()
	out["links"] = a.pageLinks()
	cats := []Obj{}
	if a.sBool("features", "categories") {
		for _, k := range a.enabledRes(ctx, "categories", nil) {
			cats = append(cats, pick(k, "id", "name", "icon", "description"))
		}
	}
	out["categories"] = cats
	faqs := []Obj{}
	for _, f := range a.enabledRes(ctx, "faqs", nil) {
		faqs = append(faqs, Obj{"q": f["question"], "a": f["answer"]})
	}
	out["faqs"] = faqs
	plans := []Obj{}
	for _, p := range a.enabledRes(ctx, "plans", nil) {
		plans = append(plans, pick(p, "id", "name", "price", "credits", "badge"))
	}
	out["plans"] = plans
	out["credit"] = a.balance(ctx, u.ID)
	return out, nil
}

func (a *App) appHome(ctx context.Context, c *appCtx) (any, *appErr) {
	car := []Obj{}
	for _, k := range a.enabledRes(ctx, "carousel", nil) {
		row := pick(k, "id", "title", "subtitle", "image", "videoId", "link")
		if v := str(k, "videoId"); v != "" {
			if e, ok := a.cat.get(v); !ok || !e.E {
				continue
			}
		}
		car = append(car, row)
	}
	tabs := a.tabsOf(ctx, "home")
	first := ""
	if len(tabs) > 0 {
		first = str(tabs[0], "id")
	}
	return Obj{"carousel": car, "tabs": tabs, "first": a.tabContent(ctx, "home", first, fOpts{})}, nil
}

func (a *App) appCategory(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		ID string `json:"id"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	if in.ID == "home" || !a.scopeOK(ctx, in.ID) {
		return nil, aerr("not_found", "Category not found")
	}
	cat, _ := dbGet[Obj](ctx, a.st, "res/categories/"+in.ID)
	tabs := a.tabsOf(ctx, in.ID)
	first := ""
	if len(tabs) > 0 {
		first = str(tabs[0], "id")
	}
	return Obj{"category": pick(cat, "id", "name", "icon", "description"), "tabs": tabs, "first": a.tabContent(ctx, in.ID, first, fOpts{})}, nil
}

func (a *App) appTab(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		Scope   string    `json:"scope"`
		Tab     string    `json:"tab"`
		Filters filtersIn `json:"filters"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	if !a.scopeOK(ctx, in.Scope) {
		return nil, aerr("not_found", "Not found")
	}
	if in.Tab != "" {
		t, ok := dbGet[Obj](ctx, a.st, "res/tabs/"+in.Tab)
		if !ok || str(t, "scope") != in.Scope || !flag(t, "enabled") {
			return nil, aerr("not_found", "Tab not found")
		}
	}
	return a.tabContent(ctx, in.Scope, in.Tab, in.Filters.opts()), nil
}

func (a *App) appList(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		Scope   string    `json:"scope"`
		Tab     string    `json:"tab"`
		Cursor  int       `json:"cursor"`
		Filters filtersIn `json:"filters"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	if !a.scopeOK(ctx, in.Scope) {
		return nil, aerr("not_found", "Not found")
	}
	pg, next := paginate(a.tabItems(in.Scope, in.Tab, in.Filters.opts()), in.Cursor, a.pageSize())
	return Obj{"items": cards(pg), "next": nextVal(next)}, nil
}

func (a *App) appSection(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		ID      string    `json:"id"`
		Cursor  int       `json:"cursor"`
		Filters filtersIn `json:"filters"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	sec, ok := dbGet[Obj](ctx, a.st, "res/sections/"+in.ID)
	if !ok || !reID.MatchString(in.ID) || !flag(sec, "enabled") {
		return nil, aerr("not_found", "Section not found")
	}
	sec["id"] = in.ID
	pg, next := paginate(a.sectionItems(sec, in.Filters.opts()), in.Cursor, a.pageSize())
	return Obj{"title": sec["title"], "items": cards(pg), "next": nextVal(next)}, nil
}

func (a *App) appSearch(ctx context.Context, c *appCtx) (any, *appErr) {
	if !a.sBool("features", "search") {
		return nil, aerr("disabled", "Search is turned off")
	}
	var in struct {
		Q       string    `json:"q"`
		Scope   string    `json:"scope"`
		Cursor  int       `json:"cursor"`
		Filters filtersIn `json:"filters"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	q := strings.TrimSpace(clip(in.Q, 80))
	if in.Scope != "" && !a.scopeOK(ctx, in.Scope) {
		return nil, aerr("not_found", "Category not found")
	}
	var items []*vEntry
	if len([]rune(q)) < a.sInt("app", "searchMinChars") {
		for _, e := range a.cat.all() {
			if e.E && (in.Scope == "" || e.S == in.Scope) && in.Filters.opts().match(e) {
				items = append(items, e)
			}
		}
	} else {
		items = a.searchItems(q, in.Scope, in.Filters.opts())
		if in.Cursor == 0 {
			a.stat("searches", 1)
		}
	}
	pg, next := paginate(items, in.Cursor, a.pageSize())
	return Obj{"items": cards(pg), "next": nextVal(next), "total": len(items)}, nil
}

func (a *App) appVideo(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		ID string `json:"id"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	e, ok := a.cat.get(in.ID)
	if !ok || !e.E {
		return nil, aerr("not_found", "This video is not available")
	}
	v, ok := dbGet[Video](ctx, a.st, "videos/"+in.ID)
	if !ok {
		return nil, aerr("not_found", "This video is not available")
	}
	parts := []Obj{}
	for _, p := range v.Parts {
		parts = append(parts, Obj{"id": p.ID, "title": p.Title, "dur": p.Dur})
	}
	seasons := []Obj{}
	for _, s := range v.Seasons {
		eps := []Obj{}
		for _, ep := range s.Episodes {
			eps = append(eps, Obj{"id": ep.ID, "n": ep.N, "title": ep.Title, "thumb": ep.Thumb, "dur": ep.Dur})
		}
		seasons = append(seasons, Obj{"n": s.N, "title": s.Title, "episodes": eps})
	}
	a.buf.Inc("videos/"+in.ID+"/views", 1)
	return Obj{"id": v.ID, "title": v.Title, "description": v.Description, "thumb": v.Thumb, "banner": v.Banner, "orient": v.Orient,
		"tags": v.Tags, "year": v.Year, "type": v.Type, "quality": v.Quality, "language": v.Language, "rating": v.Rating, "duration": v.Dur,
		"parts": parts, "seasons": seasons, "related": cards(a.relatedItems(e, 12)),
		"cost": Obj{"play": a.sInt("credits", "playCost"), "download": a.sInt("credits", "downloadCost")}}, nil
}

// ---------------- play / download / resolve ----------------

type playReq struct {
	ID      string `json:"id"`
	Ref     string `json:"ref"`
	URL     string `json:"url"`
	Quality string `json:"quality"`
	Confirm bool   `json:"confirm"`
}

func (a *App) trackPaste(userID, kind, label string) {
	f, metric := "pl", "plays"
	if kind == "download" {
		f, metric = "dl", "downloads"
	}
	a.stat(metric, 1)
	a.act(userID, f, 1)
	day := today()
	a.buf.Set("userEvents/"+userID+"/"+day+"/"+pushID(), Obj{"t": kind, "v": "link", "n": clip(label, 160), "ts": nowMs()})
	a.buf.Inc("userDays/"+userID+"/"+day, 1)
}

// appPlayDownload: with confirm=false it only reports the price. With confirm=true the server first
// resolves the link and ONLY THEN deducts the credit. Source links never leave the server.
func (a *App) appPlayDownload(kind string) appFn {
	return func(ctx context.Context, c *appCtx) (any, *appErr) {
		var in playReq
		if e := decodeBody(c, &in); e != nil {
			return nil, e
		}
		u := c.Dev
		cost := a.sInt("credits", kind+"Cost")
		var link, label, vid, ukey string
		if in.URL != "" {
			if !a.sBool("features", "pasteLink") || !a.sBool("resolver", "pasteEnabled") {
				return nil, aerr("disabled", "Pasting links is turned off")
			}
			if !a.hostAllowed(in.URL) {
				return nil, aerr("host_not_allowed", "This link is not supported")
			}
			link, label, ukey = in.URL, "Pasted link", "u"+sha256Hex(in.URL)[:20]
		} else {
			e, ok := a.cat.get(in.ID)
			if !ok || !e.E {
				return nil, aerr("not_found", "This video is not available")
			}
			v, ok := dbGet[Video](ctx, a.st, "videos/"+in.ID)
			if !ok {
				return nil, aerr("not_found", "This video is not available")
			}
			if link, label, ok = sourceURL(&v, in.Ref); !ok {
				return nil, aerr("not_found", "This part is not available")
			}
			vid, ukey = in.ID, safeKey(in.ID+"_"+in.Ref)
		}
		unlockPath := "unlock/" + u.ID + "/" + kind[:1] + "_" + ukey
		free := cost <= 0
		if !free {
			if ts, ok := dbGet[int64](ctx, a.st, unlockPath); ok && nowMs()-ts < int64(a.sInt("credits", "replayMinutes"))*60000 {
				free = true
			}
		}
		bal := a.balance(ctx, u.ID)
		if !in.Confirm {
			return Obj{"cost": cost, "free": free, "balance": bal}, nil
		}
		defer a.lock(u.ID)()
		if !free && bal < int64(cost) {
			return nil, aerr("insufficient_credits", "You do not have enough credits.")
		}
		res, err := a.resolve(ctx, link, kind)
		if errors.Is(err, errResolverOff) {
			return nil, aerr("resolver_off", "Streaming is not available yet. Please try later.")
		}
		if err != nil {
			return nil, aerr("resolve_failed", "Could not get this video right now. You were not charged.")
		}
		if !free {
			nb, err := a.adjustCredit(ctx, u.ID, -int64(cost), kind, label)
			if errors.Is(err, errInsufficient) {
				return nil, aerr("insufficient_credits", "You do not have enough credits.")
			}
			if err != nil {
				return nil, aerr("server_busy", "Please try again. You were not charged.")
			}
			bal = nb
		}
		_ = a.st.Set(ctx, unlockPath, nowMs())
		tk := "play"
		if kind == "download" {
			tk = "dl"
		}
		if vid != "" {
			a.trackVideo(u.ID, tk, vid, label)
		} else {
			a.trackPaste(u.ID, kind, label)
		}
		out := Obj{"balance": bal, "title": label, "qualities": res.Qualities, "headers": res.Headers, "expires": res.Expires, "master": res.Master}
		if kind == "play" {
			out["playUrl"] = res.Play
			return out, nil
		}
		dl := res.Download
		for _, q := range res.Qualities {
			if in.Quality != "" && q.Label == in.Quality {
				dl = q.URL
			}
		}
		out["downloadUrl"], out["filename"] = dl, safeKey(clip(label, 80))+".mp4"
		return out, nil
	}
}

// appResolve returns metadata for a pasted link. It deliberately returns NO playable or
// downloadable URLs: those are only released by play/download after the credit is charged.
func (a *App) appResolve(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		URL string `json:"url"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	if !a.sBool("features", "pasteLink") || !a.sBool("resolver", "pasteEnabled") {
		return nil, aerr("disabled", "Pasting links is turned off")
	}
	if !a.hostAllowed(in.URL) {
		return nil, aerr("host_not_allowed", "This link is not supported")
	}
	if ok, _ := a.rl.hit("res:"+c.Dev.ID, 12, 60000, 0, 0); !ok {
		return nil, aerr("rate_limited", "Please wait a moment before checking another link.")
	}
	res, err := a.resolve(ctx, in.URL, "info")
	if errors.Is(err, errResolverOff) {
		return nil, aerr("resolver_off", "Link checking is not available yet.")
	}
	if err != nil {
		return nil, aerr("resolve_failed", "Could not read this link.")
	}
	qs := []Obj{}
	for _, q := range res.Qualities {
		qs = append(qs, Obj{"label": q.Label, "height": q.Height, "size": q.Size, "kind": q.Kind, "ext": q.Ext})
	}
	return Obj{"title": res.Title, "description": res.Description, "thumbnail": res.Thumbnail, "duration": res.Duration,
		"qualities": qs, "hasMaster": res.Master != "", "balance": a.balance(ctx, c.Dev.ID),
		"cost": Obj{"play": a.sInt("credits", "playCost"), "download": a.sInt("credits", "downloadCost")}}, nil
}

// ---------------- wallet, carousel ----------------

func (a *App) appWallet(ctx context.Context, c *appCtx) (any, *appErr) {
	u := c.Dev
	var in struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(c.Body, &in)
	q := QueryOpts{Last: 21}
	if in.Cursor != "" && reID.MatchString(in.Cursor) {
		q.HasEnd, q.End = true, in.Cursor
	}
	kvs, _ := a.st.Query(ctx, "ledger/"+u.ID, q)
	items, last := []Obj{}, ""
	for i := len(kvs) - 1; i >= 0 && len(items) < 20; i-- {
		last = kvs[i].Key
		if kvs[i].Key == in.Cursor {
			continue
		}
		var o Obj
		if json.Unmarshal(kvs[i].Val, &o) == nil {
			items = append(items, Obj{"ts": o["ts"], "type": o["t"], "amount": o["a"], "balance": o["b"], "note": o["n"]})
		}
	}
	next := any(nil)
	if len(kvs) > 20 {
		next = last
	}
	left := a.sInt("credits", "earnDailyLimit")
	if es, ok := dbGet[EarnState](ctx, a.st, "users/"+u.ID+"/earn"); ok && es.Day == today() && left > 0 {
		left -= es.N
		if left < 0 {
			left = 0
		}
	}
	plans := []Obj{}
	for _, p := range a.enabledRes(ctx, "plans", nil) {
		plans = append(plans, pick(p, "id", "name", "price", "credits", "badge"))
	}
	return Obj{"credit": a.balance(ctx, u.ID), "history": items, "next": next, "plans": plans,
		"earn": Obj{"enabled": a.sBool("shortener", "enabled"), "reward": a.sInt("credits", "earnReward"), "leftToday": left,
			"minutes": a.sInt("credits", "earnExpiryMin")}}, nil
}

func (a *App) appCarouselClick(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		ID string `json:"id"`
	}
	if e := decodeBody(c, &in); e != nil || !reID.MatchString(in.ID) {
		return nil, aerr("bad_request", "Invalid request")
	}
	a.buf.Inc("carouselStats/"+in.ID+"/"+today(), 1)
	return Obj{"ok": true}, nil
}

func (a *App) appPing(ctx context.Context, c *appCtx) (any, *appErr) {
	return Obj{"serverTime": nowMs(), "credit": a.balance(ctx, c.Dev.ID), "t": time.Now().Unix()}, nil
}
