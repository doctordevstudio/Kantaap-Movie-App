package main

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

var errNotFound = errors.New("not found")

// vEntry is the compact in-memory catalog record. All listings, search and related lists are
// served from this index (full records are read from Firebase only on demand).
type vEntry struct {
	ID string   `json:"-"`
	T  string   `json:"t"`
	G  []string `json:"g,omitempty"`
	S  string   `json:"s"`
	B  string   `json:"b,omitempty"`
	C  []string `json:"c,omitempty"`
	Y  int      `json:"y,omitempty"`
	K  string   `json:"k"`
	H  string   `json:"h"`
	O  string   `json:"o"`
	D  int64    `json:"d"`
	P  int64    `json:"p"`
	E  bool     `json:"e"`
	A  string   `json:"a,omitempty"`
	Z  bool     `json:"z,omitempty"`
	tl string
	tg string
}

func (e *vEntry) prep() {
	e.tl = strings.ToLower(e.T)
	low := make([]string, len(e.G))
	for i, g := range e.G {
		low[i] = strings.ToLower(g)
	}
	e.tg = "|" + strings.Join(low, "|") + "|"
}

type catalog struct {
	mu     sync.RWMutex
	m      map[string]*vEntry
	sorted []*vEntry
	dirty  bool
}

func newCatalog() *catalog { return &catalog{m: map[string]*vEntry{}, dirty: true} }

func (c *catalog) load(m map[string]*vEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m = map[string]*vEntry{}
	for id, e := range m {
		if e == nil || e.T == "" {
			continue
		}
		e.ID = id
		e.prep()
		c.m[id] = e
	}
	c.dirty = true
}

func (c *catalog) put(e *vEntry) {
	c.mu.Lock()
	c.m[e.ID] = e
	c.dirty = true
	c.mu.Unlock()
}

func (c *catalog) del(id string) {
	c.mu.Lock()
	delete(c.m, id)
	c.dirty = true
	c.mu.Unlock()
}

func (c *catalog) get(id string) (*vEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.m[id]
	return e, ok
}

func (c *catalog) addPlay(id string) {
	if e, ok := c.get(id); ok {
		atomic.AddInt64(&e.P, 1)
	}
}

// all returns every entry newest first. The slice is shared: callers must not modify it.
func (c *catalog) all() []*vEntry {
	c.mu.RLock()
	if !c.dirty {
		s := c.sorted
		c.mu.RUnlock()
		return s
	}
	c.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dirty {
		s := make([]*vEntry, 0, len(c.m))
		for _, e := range c.m {
			s = append(s, e)
		}
		sort.Slice(s, func(i, j int) bool {
			if s[i].D != s[j].D {
				return s[i].D > s[j].D
			}
			return s[i].ID < s[j].ID
		})
		c.sorted = s
		c.dirty = false
	}
	return c.sorted
}

func (c *catalog) size() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.m)
}

type fOpts struct {
	Tags []string
	Year int
	Type string
}

func (f fOpts) match(e *vEntry) bool {
	if f.Year > 0 && e.Y != f.Year {
		return false
	}
	if f.Type != "" && e.K != f.Type {
		return false
	}
	if len(f.Tags) > 0 {
		hit := false
		for _, t := range f.Tags {
			if strings.Contains(e.tg, "|"+strings.ToLower(strings.TrimSpace(t))+"|") {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

func (a *App) tabItems(scope, tab string, f fOpts) []*vEntry {
	out := []*vEntry{}
	for _, e := range a.cat.all() {
		if !e.E || e.S != scope || (tab != "" && e.B != tab) || !f.match(e) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (a *App) sectionItems(sec Obj, f fOpts) []*vEntry {
	tab, kind, sid := str(sec, "tab"), str(sec, "kind"), str(sec, "id")
	out := []*vEntry{}
	for _, e := range a.cat.all() {
		if !e.E || e.B != tab || !f.match(e) {
			continue
		}
		if kind == "trending" || kind == "custom" {
			in := false
			for _, s := range e.C {
				if s == sid {
					in = true
					break
				}
			}
			if !in {
				continue
			}
		}
		out = append(out, e)
	}
	if kind == "most_watched" {
		sort.SliceStable(out, func(i, j int) bool { return atomic.LoadInt64(&out[i].P) > atomic.LoadInt64(&out[j].P) })
	}
	return out
}

func paginate(items []*vEntry, cursor, limit int) ([]*vEntry, int) {
	if cursor < 0 || cursor > len(items) {
		cursor = len(items)
	}
	if limit < 1 {
		limit = 20
	}
	end, next := cursor+limit, -1
	if end < len(items) {
		next = end
	} else {
		end = len(items)
	}
	return items[cursor:end], next
}

func card(e *vEntry) Obj {
	return Obj{"id": e.ID, "title": e.T, "thumb": e.H, "orient": e.O, "year": e.Y, "type": e.K}
}

func cards(items []*vEntry) []Obj {
	out := make([]Obj, 0, len(items))
	for _, e := range items {
		out = append(out, card(e))
	}
	return out
}

func (a *App) searchItems(q, scope string, f fOpts) []*vEntry {
	toks := strings.Fields(strings.ToLower(q))
	type scored struct {
		e *vEntry
		s int
	}
	var res []scored
	for _, e := range a.cat.all() {
		if !e.E || (scope != "" && e.S != scope) || !f.match(e) {
			continue
		}
		ok, s := true, 0
		for _, t := range toks {
			switch {
			case strings.HasPrefix(e.tl, t):
				s += 3
			case strings.Contains(e.tl, t):
				s += 2
			case strings.Contains(e.tg, t):
				s++
			default:
				ok = false
			}
		}
		if ok {
			res = append(res, scored{e, s})
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].s > res[j].s })
	out := make([]*vEntry, len(res))
	for i, r := range res {
		out[i] = r.e
	}
	return out
}

func (a *App) relatedItems(e *vEntry, n int) []*vEntry {
	type sc struct {
		e *vEntry
		s int
	}
	var res []sc
	for _, o := range a.cat.all() {
		if o.ID == e.ID || !o.E || o.S != e.S {
			continue
		}
		s := 0
		for _, g := range e.G {
			if strings.Contains(o.tg, "|"+strings.ToLower(g)+"|") {
				s += 2
			}
		}
		if o.B != "" && o.B == e.B {
			s++
		}
		res = append(res, sc{o, s})
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].s > res[j].s })
	out := []*vEntry{}
	for i := 0; i < len(res) && i < n; i++ {
		out = append(out, res[i].e)
	}
	return out
}

func (a *App) tagsFor(scope, tab string) []string {
	cnt := map[string]int{}
	for _, e := range a.cat.all() {
		if e.E && e.S == scope && (tab == "" || e.B == tab) {
			for _, g := range e.G {
				cnt[g]++
			}
		}
	}
	tags := make([]string, 0, len(cnt))
	for t := range cnt {
		tags = append(tags, t)
	}
	sort.Slice(tags, func(i, j int) bool {
		if cnt[tags[i]] != cnt[tags[j]] {
			return cnt[tags[i]] > cnt[tags[j]]
		}
		return tags[i] < tags[j]
	})
	if len(tags) > 40 {
		tags = tags[:40]
	}
	return tags
}

func entryOf(v *Video) *vEntry {
	e := &vEntry{ID: v.ID, T: v.Title, G: v.Tags, S: v.Scope, B: v.Tab, C: v.Sections, Y: v.Year, K: v.Type,
		H: v.Thumb, O: v.Orient, D: v.Created, P: v.Plays, E: v.Enabled, A: v.AddedBy, Z: len(v.Seasons) > 0}
	e.prep()
	return e
}

func (a *App) loadCatalog(ctx context.Context) error {
	m, _, err := dbGetE[map[string]*vEntry](ctx, a.raw, "vidx")
	if err != nil {
		return err
	}
	a.cat.load(m)
	return nil
}

// ---------------- validation and saving ----------------

type actor struct{ ID, Role string }

func (a *App) hostAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	if a.sBool("resolver", "allowAnyHost") {
		return true
	}
	h := strings.ToLower(u.Hostname())
	for _, d := range a.sList("resolver", "allowedHosts") {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && (h == d || strings.HasSuffix(h, "."+d)) {
			return true
		}
	}
	return false
}

func (a *App) checkLink(label, raw string) error {
	if !a.hostAllowed(raw) {
		return errors.New(label + ": link must be on one of your allowed domains (Settings > Link resolver > Allowed hosts)")
	}
	return nil
}

func (a *App) cleanVideo(ctx context.Context, v *Video) error {
	v.Title = strings.TrimSpace(clip(v.Title, 200))
	if v.Title == "" {
		return errors.New("title is required")
	}
	v.Description = clip(v.Description, 4000)
	if !isHTTPURL(v.Thumb) {
		return errors.New("thumbnail must be an http(s) image link")
	}
	if v.Banner != "" && !isHTTPURL(v.Banner) {
		return errors.New("banner must be an http(s) image link")
	}
	if v.Orient != "v" && v.Orient != "h" {
		v.Orient = "v"
	}
	switch v.Type {
	case "movie", "series", "live", "video":
	default:
		v.Type = "movie"
	}
	seen := map[string]bool{}
	tags := []string{}
	for _, t := range v.Tags {
		t = clip(strings.TrimSpace(t), 40)
		if t != "" && !seen[strings.ToLower(t)] && len(tags) < 20 {
			seen[strings.ToLower(t)] = true
			tags = append(tags, t)
		}
	}
	v.Tags = tags
	if v.Year != 0 && (v.Year < 1900 || v.Year > 2100) {
		return errors.New("release year looks wrong")
	}
	if v.Rating < 0 || v.Rating > 10 {
		return errors.New("rating must be between 0 and 10")
	}
	v.Quality, v.Language = clip(v.Quality, 20), clip(v.Language, 30)
	if v.Scope != "home" {
		if _, ok := dbGet[Obj](ctx, a.st, "res/categories/"+v.Scope); !ok || !reID.MatchString(v.Scope) {
			return errors.New("choose Home or an existing category")
		}
	}
	if v.Tab != "" {
		t, ok := dbGet[Obj](ctx, a.st, "res/tabs/"+v.Tab)
		if !ok || str(t, "scope") != v.Scope {
			return errors.New("the tab does not belong to the selected category/home")
		}
	}
	secs := []string{}
	if v.Tab != "" {
		for _, sid := range v.Sections {
			s, ok := dbGet[Obj](ctx, a.st, "res/sections/"+sid)
			if !ok || str(s, "tab") != v.Tab {
				return errors.New("a selected section does not belong to the selected tab")
			}
			secs = append(secs, sid)
		}
	}
	v.Sections = secs
	if v.URL != "" {
		if err := a.checkLink("video link", v.URL); err != nil {
			return err
		}
	}
	if len(v.Parts) > 40 || len(v.Seasons) > 60 {
		return errors.New("too many parts or seasons")
	}
	for i := range v.Parts {
		p := &v.Parts[i]
		p.ID = "p" + strconv.Itoa(i+1)
		p.Title = clip(strings.TrimSpace(p.Title), 120)
		if p.Title == "" {
			p.Title = "Part " + strconv.Itoa(i+1)
		}
		if err := a.checkLink("part "+strconv.Itoa(i+1), p.URL); err != nil {
			return err
		}
	}
	total := 0
	for i := range v.Seasons {
		s := &v.Seasons[i]
		if s.N < 1 {
			s.N = i + 1
		}
		s.Title = clip(strings.TrimSpace(s.Title), 120)
		if s.Title == "" {
			s.Title = "Season " + strconv.Itoa(s.N)
		}
		for j := range s.Episodes {
			ep := &s.Episodes[j]
			if ep.N < 1 {
				ep.N = j + 1
			}
			ep.ID = "s" + strconv.Itoa(s.N) + "e" + strconv.Itoa(ep.N)
			ep.Title = clip(strings.TrimSpace(ep.Title), 160)
			if ep.Title == "" {
				ep.Title = "Episode " + strconv.Itoa(ep.N)
			}
			if ep.Thumb != "" && !isHTTPURL(ep.Thumb) {
				return errors.New("episode thumbnail must be an http(s) link")
			}
			if err := a.checkLink("S"+strconv.Itoa(s.N)+"E"+strconv.Itoa(ep.N), ep.URL); err != nil {
				return err
			}
			total++
		}
		if total > 3000 {
			return errors.New("too many episodes")
		}
	}
	switch v.Type {
	case "series":
		if total == 0 {
			return errors.New("a series needs at least one season with an episode")
		}
		v.URL, v.Parts = "", nil
	case "movie":
		if v.URL == "" && len(v.Parts) == 0 {
			return errors.New("a movie needs a video link or at least one part")
		}
		v.Seasons = nil
	default:
		if v.URL == "" {
			return errors.New("video link is required")
		}
		v.Parts, v.Seasons = nil, nil
	}
	return nil
}

func (a *App) saveVideo(ctx context.Context, who actor, id string, v *Video) (*Video, error) {
	v.Plays, v.Downloads, v.Views = 0, 0, 0
	if id != "" {
		old, ok := dbGet[Video](ctx, a.st, "videos/"+id)
		if !ok {
			return nil, errNotFound
		}
		if who.Role != "owner" && old.AddedBy != who.ID {
			return nil, errors.New("you can only edit videos you added")
		}
		v.ID, v.Created, v.AddedBy = id, old.Created, old.AddedBy
		v.Plays, v.Downloads, v.Views = old.Plays, old.Downloads, old.Views
		if ce, ok := a.cat.get(id); ok {
			v.Plays = atomic.LoadInt64(&ce.P)
		}
	} else {
		v.ID, v.Created, v.AddedBy = randHex(6), nowMs(), who.ID
	}
	if err := a.cleanVideo(ctx, v); err != nil {
		return nil, err
	}
	v.Updated = nowMs()
	e := entryOf(v)
	upd := Obj{"videos/" + v.ID: v, "vidx/" + v.ID: e}
	if id == "" {
		upd["adminVideos/"+v.AddedBy+"/"+v.ID] = v.Created
	}
	if err := a.st.Update(ctx, "", upd); err != nil {
		return nil, err
	}
	if id == "" {
		a.buf.Inc("admins/"+v.AddedBy+"/vc", 1)
	}
	a.cat.put(e)
	return v, nil
}

func (a *App) deleteVideo(ctx context.Context, id string) error {
	old, ok := dbGet[Video](ctx, a.st, "videos/"+id)
	if !ok {
		return errNotFound
	}
	upd := Obj{"videos/" + id: nil, "vidx/" + id: nil}
	if old.AddedBy != "" {
		upd["adminVideos/"+old.AddedBy+"/"+id] = nil
		a.buf.Inc("admins/"+old.AddedBy+"/vc", -1)
	}
	if err := a.st.Update(ctx, "", upd); err != nil {
		return err
	}
	a.cat.del(id)
	return nil
}

// stripSection removes a deleted section id from every video that used it.
func (a *App) stripSection(ctx context.Context, sid string) {
	for _, e := range a.cat.all() {
		has := false
		for _, s := range e.C {
			if s == sid {
				has = true
			}
		}
		if !has {
			continue
		}
		keep := []string{}
		for _, s := range e.C {
			if s != sid {
				keep = append(keep, s)
			}
		}
		var kv any = keep
		if len(keep) == 0 {
			kv = nil
		}
		_ = a.st.Update(ctx, "", Obj{"videos/" + e.ID + "/sections": kv, "vidx/" + e.ID + "/c": kv})
		ne := *e
		ne.C = keep
		a.cat.put(&ne)
	}
}

// sourceURL finds the server-side link for a play/download reference (never sent to the app).
func sourceURL(v *Video, ref string) (link, label string, ok bool) {
	if ref == "" {
		if v.URL != "" {
			return v.URL, v.Title, true
		}
		if len(v.Parts) > 0 {
			return v.Parts[0].URL, v.Title + " - " + v.Parts[0].Title, true
		}
		return "", "", false
	}
	for _, p := range v.Parts {
		if p.ID == ref {
			return p.URL, v.Title + " - " + p.Title, true
		}
	}
	for _, s := range v.Seasons {
		for _, ep := range s.Episodes {
			if ep.ID == ref {
				return ep.URL, v.Title + " - S" + strconv.Itoa(s.N) + "E" + strconv.Itoa(ep.N), true
			}
		}
	}
	return "", "", false
}

// trackVideo records a play/download for stats, per-user history and popularity ranking.
func (a *App) trackVideo(userID, kind, vid, title string) {
	ts, day := nowMs(), today()
	f, metric, ev := "pl", "plays", "play"
	if kind == "dl" {
		f, metric, ev = "dl", "downloads", "download"
	}
	a.stat(metric, 1)
	a.act(userID, f, 1)
	base := "userVideos/" + userID + "/" + vid
	a.buf.Inc(base+"/"+f, 1)
	a.buf.Set(base+"/t", clip(title, 160))
	a.buf.Set(base+"/ts", ts)
	a.buf.Set("userEvents/"+userID+"/"+day+"/"+pushID(), Obj{"t": ev, "v": vid, "n": clip(title, 160), "ts": ts})
	a.buf.Inc("userDays/"+userID+"/"+day, 1)
	if kind == "dl" {
		a.buf.Inc("videos/"+vid+"/downloads", 1)
		return
	}
	a.cat.addPlay(vid)
	a.buf.Inc("videos/"+vid+"/plays", 1)
	a.buf.Inc("vidx/"+vid+"/p", 1)
}
