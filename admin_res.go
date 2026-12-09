package main

import (
	"encoding/json"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
)

type RField struct {
	K     string `json:"k"`
	Label string `json:"label"`
	Type  string `json:"type"` // text textarea url bool int color select list ref
	Opts  string `json:"opts,omitempty"`
	Req   bool   `json:"req,omitempty"`
	Max   int    `json:"max,omitempty"`
	Def   any    `json:"def,omitempty"`
	Help  string `json:"help,omitempty"`
}

type Res struct {
	Name   string   `json:"name"`
	Title  string   `json:"title"`
	Fields []RField `json:"fields"`
	IDKey  string   `json:"idKey,omitempty"`
}

var resources = []Res{
	{Name: "categories", Title: "Categories", Fields: []RField{
		{K: "name", Label: "Name", Type: "text", Req: true, Max: 60},
		{K: "icon", Label: "Icon URL", Type: "url"},
		{K: "description", Label: "Description", Type: "text", Max: 200},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "tabs", Title: "Tabs", Fields: []RField{
		{K: "scope", Label: "Belongs to", Type: "ref", Opts: "scope", Req: true},
		{K: "name", Label: "Tab name", Type: "text", Req: true, Max: 40},
		{K: "type", Label: "Kind", Type: "select", Opts: "movie|series|live|custom", Def: "custom"},
		{K: "filters", Label: "Show filter icon", Type: "bool", Def: true},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "sections", Title: "Sections", Fields: []RField{
		{K: "tab", Label: "Tab", Type: "ref", Opts: "tabs", Req: true},
		{K: "title", Label: "Title (Trending, Most watched ...)", Type: "text", Req: true, Max: 60},
		{K: "kind", Label: "Content", Type: "select", Opts: "trending|most_watched|latest|custom", Def: "trending",
			Help: "most_watched and latest fill automatically. trending and custom list the videos you assign."},
		{K: "layout", Label: "Scrolling", Type: "select", Opts: "horizontal|vertical", Def: "horizontal",
			Help: "Vertical is a 2-column grid with infinite scroll and no See all. Only the last section of a tab may be vertical."},
		{K: "limit", Label: "Items in the horizontal row", Type: "int", Def: 12},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "carousel", Title: "Carousel", Fields: []RField{
		{K: "title", Label: "Title", Type: "text", Max: 100},
		{K: "subtitle", Label: "Subtitle", Type: "text", Max: 200},
		{K: "image", Label: "Image URL (wide)", Type: "url", Req: true},
		{K: "videoId", Label: "Opens video (video id)", Type: "text", Max: 40},
		{K: "link", Label: "Or opens link in browser", Type: "url"},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "plans", Title: "Credit plans", Fields: []RField{
		{K: "name", Label: "Plan name", Type: "text", Req: true, Max: 40},
		{K: "price", Label: "Price (INR)", Type: "int", Def: 5},
		{K: "credits", Label: "Credits", Type: "int", Def: 25},
		{K: "badge", Label: "Badge (e.g. Best value)", Type: "text", Max: 24},
		{K: "upi", Label: "Pay to UPI (empty = random)", Type: "ref", Opts: "upi"},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "upi", Title: "UPI accounts", Fields: []RField{
		{K: "name", Label: "Label", Type: "text", Req: true, Max: 60},
		{K: "upiId", Label: "UPI ID", Type: "text", Req: true, Max: 80},
		{K: "chatId", Label: "Provider Telegram chat id", Type: "text", Max: 30},
		{K: "weight", Label: "Weight for random pick", Type: "int", Def: 1},
		{K: "note", Label: "Note", Type: "text", Max: 200},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "shorteners", Title: "Shortener providers", Fields: []RField{
		{K: "name", Label: "Name", Type: "text", Req: true, Max: 60},
		{K: "mode", Label: "Mode", Type: "select", Opts: "template|api", Def: "template",
			Help: "template: build the link from the URL below. api: call the URL, read the short link from the JSON path."},
		{K: "url", Label: "URL template", Type: "text", Req: true, Max: 1000,
			Help: "Placeholders: {url} {url_enc} {key} {alias}. {url} is your /callback link."},
		{K: "apiKey", Label: "API key", Type: "text", Max: 200},
		{K: "jsonPath", Label: "JSON path of the short link (api mode)", Type: "text", Max: 80, Def: "shortenedUrl"},
		{K: "weight", Label: "Weight", Type: "int", Def: 1},
		{K: "minSeconds", Label: "Minimum seconds override (0 = default)", Type: "int", Def: 0},
		{K: "reward", Label: "Reward override (0 = default)", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "faqs", Title: "FAQs", Fields: []RField{
		{K: "question", Label: "Question", Type: "text", Req: true, Max: 200},
		{K: "answer", Label: "Answer", Type: "textarea", Req: true, Max: 3000},
		{K: "order", Label: "Order", Type: "int", Def: 0},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
	{Name: "pages", Title: "Pages", IDKey: "slug", Fields: []RField{
		{K: "slug", Label: "Slug (privacy_policy, terms_and_conditions, about_me, hire_me, support, dmca)", Type: "text", Req: true, Max: 40},
		{K: "title", Label: "Title", Type: "text", Req: true, Max: 120},
		{K: "html", Label: "HTML", Type: "textarea", Max: 200000},
		{K: "enabled", Label: "Enabled", Type: "bool", Def: true},
	}},
}

func findRes(name string) *Res {
	for i := range resources {
		if resources[i].Name == name {
			return &resources[i]
		}
	}
	return nil
}

func (a *App) listRes(ctx context.Context, name string) []Obj {
	m, _ := dbGet[map[string]Obj](ctx, a.st, "res/"+name)
	out := make([]Obj, 0, len(m))
	for id, o := range m {
		o["id"] = id
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if oi, oj := num(out[i], "order"), num(out[j], "order"); oi != oj {
			return oi < oj
		}
		if ci, cj := num(out[i], "createdAt"), num(out[j], "createdAt"); ci != cj {
			return ci < cj
		}
		return str(out[i], "id") < str(out[j], "id")
	})
	return out
}

func coerceField(f RField, in any) (any, error) {
	switch f.Type {
	case "bool":
		b, ok := in.(bool)
		if !ok {
			return nil, fmt.Errorf("%s must be on or off", f.Label)
		}
		return b, nil
	case "int":
		n, ok := in.(float64)
		if !ok {
			s, isStr := in.(string)
			x, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if !isStr || err != nil {
				return nil, fmt.Errorf("%s must be a number", f.Label)
			}
			n = x
		}
		if n < -1e9 || n > 1e9 {
			return nil, fmt.Errorf("%s is out of range", f.Label)
		}
		return int64(n), nil
	case "color":
		s, _ := in.(string)
		if s != "" && !reColor.MatchString(s) {
			return nil, fmt.Errorf("%s must be a hex colour", f.Label)
		}
		return s, nil
	case "url":
		s, _ := in.(string)
		s = strings.TrimSpace(s)
		if s != "" && !isHTTPURL(s) {
			return nil, fmt.Errorf("%s must be an http(s) link", f.Label)
		}
		return clip(s, 1000), nil
	case "select":
		s, _ := in.(string)
		for _, o := range strings.Split(f.Opts, "|") {
			if o == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%s: choose one of %s", f.Label, f.Opts)
	case "ref":
		s, _ := in.(string)
		if s != "" && !reID.MatchString(s) {
			return nil, fmt.Errorf("%s is invalid", f.Label)
		}
		return s, nil
	}
	s, ok := in.(string)
	if !ok {
		return nil, fmt.Errorf("%s must be text", f.Label)
	}
	max := f.Max
	if max == 0 {
		max = 300
		if f.Type == "textarea" {
			max = 5000
		}
	}
	return clip(strings.TrimSpace(s), max), nil
}

func (a *App) coerceRes(res *Res, in, base Obj, create bool) (Obj, error) {
	out := Obj{}
	for k, v := range base {
		out[k] = v
	}
	for _, f := range res.Fields {
		raw, ok := in[f.K]
		if !ok {
			if create && f.Def != nil {
				out[f.K] = f.Def
			}
			continue
		}
		v, err := coerceField(f, raw)
		if err != nil {
			return nil, err
		}
		out[f.K] = v
	}
	for _, f := range res.Fields {
		if f.Req {
			if s, isStr := out[f.K].(string); isStr && s == "" {
				return nil, fmt.Errorf("%s is required", f.Label)
			}
		}
	}
	return out, nil
}

func (a *App) resCheck(ctx context.Context, res *Res, id string, o Obj) error {
	switch res.Name {
	case "tabs":
		if sc := str(o, "scope"); sc != "home" {
			if _, ok := dbGet[Obj](ctx, a.st, "res/categories/"+sc); !ok {
				return errors.New("choose Home or an existing category")
			}
		}
	case "sections":
		if _, ok := dbGet[Obj](ctx, a.st, "res/tabs/"+str(o, "tab")); !ok {
			return errors.New("choose an existing tab")
		}
		myOrder, vertical := num(o, "order"), str(o, "layout") == "vertical"
		for _, other := range a.listRes(ctx, "sections") {
			if str(other, "id") == id || str(other, "tab") != str(o, "tab") {
				continue
			}
			ov := str(other, "layout") == "vertical"
			if vertical && ov {
				return errors.New("only one vertical section is allowed per tab")
			}
			if vertical && num(other, "order") >= myOrder {
				return errors.New("a vertical section appears last: give it a higher order than the other sections")
			}
			if !vertical && ov && myOrder >= num(other, "order") {
				return errors.New("the vertical section must stay last: give this section a lower order")
			}
		}
	case "plans":
		if num(o, "price") <= 0 || num(o, "credits") <= 0 {
			return errors.New("price and credits must be greater than zero")
		}
		if u := str(o, "upi"); u != "" {
			if _, ok := dbGet[Obj](ctx, a.st, "res/upi/"+u); !ok {
				return errors.New("the selected UPI account does not exist")
			}
		}
	case "upi":
		if !reUPI.MatchString(str(o, "upiId")) {
			return errors.New("UPI ID looks invalid (example: name@bank)")
		}
	case "carousel":
		if v := str(o, "videoId"); v != "" {
			if _, ok := a.cat.get(v); !ok {
				return errors.New("no video with that id")
			}
		}
	case "shorteners":
		if !strings.Contains(str(o, "url"), "{url") {
			return errors.New("URL template must contain {url} or {url_enc}")
		}
		if !strings.HasPrefix(str(o, "url"), "http") {
			return errors.New("URL template must start with http")
		}
	case "pages":
		if !reSlug.MatchString(id) {
			return errors.New("slug may use a-z, 0-9 and _ only")
		}
	}
	return nil
}

func (a *App) hResList(w http.ResponseWriter, r *http.Request, s *Sess) {
	res := findRes(r.PathValue("res"))
	if res == nil {
		jsonErr(w, 404, "unknown resource")
		return
	}
	writeJSON(w, 200, Obj{"ok": true, "items": a.listRes(r.Context(), res.Name)})
}

func (a *App) hResCreate(w http.ResponseWriter, r *http.Request, s *Sess) {
	res := findRes(r.PathValue("res"))
	if res == nil {
		jsonErr(w, 404, "unknown resource")
		return
	}
	var in Obj
	if !readJSON(w, r, 400000, &in) {
		return
	}
	ctx := r.Context()
	obj, err := a.coerceRes(res, in, nil, true)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	id := randHex(5)
	if res.IDKey != "" {
		id = strings.ToLower(str(obj, res.IDKey))
		if !reSlug.MatchString(id) {
			jsonErr(w, 400, "slug may use a-z, 0-9 and _ only (2-40 characters)")
			return
		}
		if _, ok := dbGet[Obj](ctx, a.st, "res/"+res.Name+"/"+id); ok {
			jsonErr(w, 400, "that slug already exists")
			return
		}
		obj[res.IDKey] = id
	}
	obj["id"], obj["createdAt"], obj["updatedAt"] = id, nowMs(), nowMs()
	if err := a.resCheck(ctx, res, id, obj); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if err := a.st.Set(ctx, "res/"+res.Name+"/"+id, obj); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "create_"+res.Name, id, str(obj, "name")+str(obj, "title"))
	writeJSON(w, 200, Obj{"ok": true, "item": obj})
}

func (a *App) hResUpdate(w http.ResponseWriter, r *http.Request, s *Sess) {
	res, id := findRes(r.PathValue("res")), r.PathValue("id")
	if res == nil || !reID.MatchString(id) {
		jsonErr(w, 404, "unknown resource")
		return
	}
	ctx := r.Context()
	old, ok := dbGet[Obj](ctx, a.st, "res/"+res.Name+"/"+id)
	if !ok {
		jsonErr(w, 404, "not found")
		return
	}
	var in Obj
	if !readJSON(w, r, 400000, &in) {
		return
	}
	if res.IDKey != "" {
		delete(in, res.IDKey)
	}
	obj, err := a.coerceRes(res, in, old, false)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	obj["id"], obj["updatedAt"] = id, nowMs()
	if res.IDKey != "" {
		obj[res.IDKey] = id
	}
	if err := a.resCheck(ctx, res, id, obj); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	if err := a.st.Set(ctx, "res/"+res.Name+"/"+id, obj); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "update_"+res.Name, id, str(obj, "name")+str(obj, "title"))
	writeJSON(w, 200, Obj{"ok": true, "item": obj})
}

func (a *App) hResDelete(w http.ResponseWriter, r *http.Request, s *Sess) {
	res, id := findRes(r.PathValue("res")), r.PathValue("id")
	if res == nil || !reID.MatchString(id) {
		jsonErr(w, 404, "unknown resource")
		return
	}
	ctx := r.Context()
	switch res.Name {
	case "categories":
		for _, t := range a.listRes(ctx, "tabs") {
			if str(t, "scope") == id {
				jsonErr(w, 400, "delete this category's tabs first")
				return
			}
		}
		for _, e := range a.cat.all() {
			if e.S == id {
				jsonErr(w, 400, "move or delete the videos in this category first")
				return
			}
		}
	case "tabs":
		for _, sec := range a.listRes(ctx, "sections") {
			if str(sec, "tab") == id {
				jsonErr(w, 400, "delete this tab's sections first")
				return
			}
		}
		for _, e := range a.cat.all() {
			if e.B == id {
				jsonErr(w, 400, "move or delete the videos in this tab first")
				return
			}
		}
	case "sections":
		a.stripSection(ctx, id)
	}
	if err := a.st.Delete(ctx, "res/"+res.Name+"/"+id); err != nil {
		jsonErr(w, 500, "could not delete")
		return
	}
	a.audit(r, s, "delete_"+res.Name, id, "")
	writeJSON(w, 200, Obj{"ok": true})
}

// hStructure lists categories, tabs and sections (names only) for the video editor. Any role.
func (a *App) hStructure(w http.ResponseWriter, r *http.Request, s *Sess) {
	ctx := r.Context()
	cats, tabs, secs := []Obj{}, []Obj{}, []Obj{}
	for _, c := range a.listRes(ctx, "categories") {
		cats = append(cats, Obj{"id": c["id"], "name": c["name"]})
	}
	for _, t := range a.listRes(ctx, "tabs") {
		tabs = append(tabs, Obj{"id": t["id"], "name": t["name"], "scope": t["scope"]})
	}
	for _, x := range a.listRes(ctx, "sections") {
		secs = append(secs, Obj{"id": x["id"], "title": x["title"], "tab": x["tab"], "kind": x["kind"], "layout": x["layout"]})
	}
	writeJSON(w, 200, Obj{"ok": true, "categories": cats, "tabs": tabs, "sections": secs})
}

// ---------------- settings ----------------

func (a *App) hSchema(w http.ResponseWriter, r *http.Request, s *Sess) {
	writeJSON(w, 200, Obj{"ok": true, "resources": resources, "schema": schema, "groups": groups})
}

func (a *App) hSettingsGet(w http.ResponseWriter, r *http.Request, s *Sess) {
	out := Obj{}
	for _, g := range groups {
		out[g.ID] = a.sGroup(g.ID, true)
	}
	writeJSON(w, 200, Obj{"ok": true, "values": out})
}

func (a *App) hSettingsPut(w http.ResponseWriter, r *http.Request, s *Sess) {
	g := r.PathValue("group")
	var in Obj
	if !readJSON(w, r, 200000, &in) {
		return
	}
	if err := a.saveSettings(r.Context(), g, in); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	keys := []string{}
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	a.audit(r, s, "settings_save", g, strings.Join(keys, ","))
	writeJSON(w, 200, Obj{"ok": true, "values": a.sGroup(g, true)})
}

func (a *App) hSettingsReset(w http.ResponseWriter, r *http.Request, s *Sess) {
	g := r.PathValue("group")
	if err := a.resetSettings(r.Context(), g); err != nil {
		jsonErr(w, 500, "could not reset")
		return
	}
	a.audit(r, s, "settings_reset", g, "")
	writeJSON(w, 200, Obj{"ok": true, "values": a.sGroup(g, true)})
}

func (a *App) hSettingsHistory(w http.ResponseWriter, r *http.Request, s *Sess) {
	g := r.PathValue("group")
	kvs, _ := a.st.Query(r.Context(), "settingsHistory/"+g, QueryOpts{Last: 15})
	out := []Obj{}
	for i := len(kvs) - 1; i >= 0; i-- {
		var o Obj
		if json.Unmarshal(kvs[i].Val, &o) == nil {
			out = append(out, Obj{"id": kvs[i].Key, "ts": o["ts"]})
		}
	}
	writeJSON(w, 200, Obj{"ok": true, "items": out})
}

func (a *App) hSettingsRestore(w http.ResponseWriter, r *http.Request, s *Sess) {
	g := r.PathValue("group")
	var in struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, 1024, &in) || !reID.MatchString(in.ID) {
		return
	}
	snap, ok := dbGet[Obj](r.Context(), a.st, "settingsHistory/"+g+"/"+in.ID)
	if !ok {
		jsonErr(w, 404, "version not found")
		return
	}
	v, _ := snap["v"].(map[string]any)
	if err := a.saveSettings(r.Context(), g, v); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	a.audit(r, s, "settings_restore", g, in.ID)
	writeJSON(w, 200, Obj{"ok": true, "values": a.sGroup(g, true)})
}

// ---------------- videos ----------------

func (a *App) hVideoList(w http.ResponseWriter, r *http.Request, s *Sess) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	scope, tab := r.URL.Query().Get("scope"), r.URL.Query().Get("tab")
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	items, total := []Obj{}, 0
	for _, e := range a.cat.all() {
		if s.Admin.Role != "owner" && e.A != s.Admin.ID {
			continue
		}
		if (scope != "" && e.S != scope) || (tab != "" && e.B != tab) || (q != "" && !strings.Contains(e.tl, q)) {
			continue
		}
		total++
		if total > off && len(items) < 30 {
			items = append(items, Obj{"id": e.ID, "title": e.T, "thumb": e.H, "scope": e.S, "tab": e.B, "type": e.K,
				"year": e.Y, "enabled": e.E, "plays": atomic.LoadInt64(&e.P), "addedBy": e.A, "created": e.D})
		}
	}
	writeJSON(w, 200, Obj{"ok": true, "items": items, "total": total})
}

func (a *App) hVideoGet(w http.ResponseWriter, r *http.Request, s *Sess) {
	id := r.PathValue("id")
	v, ok := dbGet[Video](r.Context(), a.st, "videos/"+id)
	if !ok || !reID.MatchString(id) || (s.Admin.Role != "owner" && v.AddedBy != s.Admin.ID) {
		jsonErr(w, 404, "video not found")
		return
	}
	writeJSON(w, 200, Obj{"ok": true, "video": v})
}

func (a *App) hVideoSave(w http.ResponseWriter, r *http.Request, s *Sess) {
	id := r.PathValue("id") // empty on create
	var v Video
	if !readJSON(w, r, 1<<20, &v) {
		return
	}
	saved, err := a.saveVideo(r.Context(), actor{s.Admin.ID, s.Admin.Role}, id, &v)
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
	a.audit(r, s, act, saved.ID, saved.Title)
	writeJSON(w, 200, Obj{"ok": true, "video": saved})
}

func (a *App) hVideoDelete(w http.ResponseWriter, r *http.Request, s *Sess) {
	id := r.PathValue("id")
	if err := a.deleteVideo(r.Context(), id); err != nil {
		jsonErr(w, 404, "video not found")
		return
	}
	a.audit(r, s, "video_delete", id, "")
	writeJSON(w, 200, Obj{"ok": true})
}
