package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func rangeOf(r *http.Request) (string, string) {
	q := r.URL.Query()
	t := today()
	switch q.Get("range") {
	case "today":
		return t, t
	case "yesterday":
		y := dayAdd(t, -1)
		return y, y
	case "all":
		return "2000-01-01", t
	}
	from, to := q.Get("from"), q.Get("to")
	if !reDay.MatchString(from) {
		from = t
	}
	if !reDay.MatchString(to) {
		to = t
	}
	if from > to {
		from, to = to, from
	}
	return from, to
}

func (a *App) sumStats(ctx context.Context, from, to string) (map[string]int64, []Obj) {
	sums := map[string]int64{}
	series := []Obj{}
	kvs, err := a.st.Query(ctx, "stats/d", QueryOpts{Start: from, HasStart: true, End: to, HasEnd: true})
	if err != nil {
		return sums, series
	}
	for _, kv := range kvs {
		var m map[string]int64
		if json.Unmarshal(kv.Val, &m) != nil {
			continue
		}
		row := Obj{"day": kv.Key}
		for k, v := range m {
			sums[k] += v
			row[k] = v
		}
		series = append(series, row)
	}
	if len(series) > 120 {
		series = series[len(series)-120:]
	}
	return sums, series
}

func (a *App) hDashboard(w http.ResponseWriter, r *http.Request, s *Sess) {
	from, to := rangeOf(r)
	a.buf.Flush(r.Context())
	sums, series := a.sumStats(r.Context(), from, to)
	writeJSON(w, 200, Obj{"ok": true, "from": from, "to": to, "sums": sums, "series": series, "videos": a.cat.size()})
}

func (a *App) actAgg(ctx context.Context, from, to string) (map[string]map[string]int64, error) {
	if len(daysBetween(from, to, 100)) > 92 {
		return nil, errors.New("choose a date range of up to 92 days to list users")
	}
	a.buf.Flush(ctx)
	kvs, err := a.st.Query(ctx, "act", QueryOpts{Start: from, HasStart: true, End: to, HasEnd: true})
	if err != nil {
		return nil, err
	}
	agg := map[string]map[string]int64{}
	for _, kv := range kvs {
		var day map[string]map[string]int64
		if json.Unmarshal(kv.Val, &day) != nil {
			continue
		}
		for uid, f := range day {
			if agg[uid] == nil {
				agg[uid] = map[string]int64{}
			}
			for k, v := range f {
				agg[uid][k] += v
			}
		}
	}
	return agg, nil
}

var metricField = map[string]string{"earn": "e", "purchase": "p", "new": "n", "old": "o", "plays": "pl", "downloads": "dl"}

func (a *App) rankUsers(ctx context.Context, agg map[string]map[string]int64, field string) []Obj {
	rows := []Obj{}
	for uid, f := range agg {
		if f[field] > 0 {
			rows = append(rows, Obj{"id": uid, "value": f[field], "plays": f["pl"], "downloads": f["dl"], "earned": f["e"], "purchased": f["p"]})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if vi, vj := rows[i]["value"].(int64), rows[j]["value"].(int64); vi != vj {
			return vi > vj
		}
		return str(rows[i], "id") < str(rows[j], "id")
	})
	return rows
}

func (a *App) hStatUsers(w http.ResponseWriter, r *http.Request, s *Sess) {
	field, ok := metricField[r.URL.Query().Get("metric")]
	if !ok {
		jsonErr(w, 400, "unknown metric")
		return
	}
	from, to := rangeOf(r)
	agg, err := a.actAgg(r.Context(), from, to)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	rows := a.rankUsers(r.Context(), agg, field)
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if off < 0 || off > len(rows) {
		off = len(rows)
	}
	end := off + 20
	if end > len(rows) {
		end = len(rows)
	}
	page := rows[off:end]
	for _, row := range page {
		if u, _ := a.getUser(r.Context(), str(row, "id")); u != nil {
			row["lastSeen"], row["created"], row["credit"] = u.LastSeen, u.Created, u.Credit
		}
	}
	writeJSON(w, 200, Obj{"ok": true, "items": page, "total": len(rows), "next": end < len(rows)})
}

func (a *App) userSummary(u *User) Obj {
	return Obj{"id": u.ID, "credit": u.Credit, "created": u.Created, "lastSeen": u.LastSeen, "ip": u.IP, "ver": u.Ver, "banned": u.Banned, "model": u.Model}
}

func (a *App) hUserSearch(w http.ResponseWriter, r *http.Request, s *Sess) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	ctx := r.Context()
	if q == "" || len(q) > 100 {
		jsonErr(w, 400, "enter a device id, IP or browser fingerprint")
		return
	}
	ids := map[string]bool{}
	if u, _ := a.getUser(ctx, q); u != nil {
		ids[u.ID] = true
	}
	for _, idx := range []string{"idx/ip/" + safeKey(q), "idx/bfp/" + safeKey(q)} {
		if m, ok := dbGet[map[string]int64](ctx, a.st, idx); ok {
			for id := range m {
				ids[id] = true
			}
		}
	}
	items := []Obj{}
	for id := range ids {
		if len(items) >= 30 {
			break
		}
		if u, _ := a.getUser(ctx, id); u != nil {
			items = append(items, a.userSummary(u))
		}
	}
	writeJSON(w, 200, Obj{"ok": true, "items": items})
}

func (a *App) hUserGet(w http.ResponseWriter, r *http.Request, s *Sess) {
	ctx, id := r.Context(), r.PathValue("id")
	u, err := a.getUser(ctx, id)
	if err != nil || u == nil {
		jsonErr(w, 404, "user not found")
		return
	}
	days, _ := dbGet[map[string]int64](ctx, a.st, "userDays/"+id)
	vids, _ := dbGet[map[string]Obj](ctx, a.st, "userVideos/"+id)
	videos := []Obj{}
	for vid, o := range vids {
		o["id"] = vid
		videos = append(videos, o)
	}
	sort.Slice(videos, func(i, j int) bool { return num(videos[i], "ts") > num(videos[j], "ts") })
	if len(videos) > 100 {
		videos = videos[:100]
	}
	led := []Obj{}
	if kvs, err := a.st.Query(ctx, "ledger/"+id, QueryOpts{Last: 40}); err == nil {
		for i := len(kvs) - 1; i >= 0; i-- {
			var o Obj
			if json.Unmarshal(kvs[i].Val, &o) == nil {
				led = append(led, o)
			}
		}
	}
	info := a.userSummary(u)
	info["pkg"], info["flags"], info["browsers"], info["rebinds"], info["earned"], info["purchased"], info["banReason"] = u.Pkg, u.Flags, u.Browsers, u.Rebinds, u.Earned, u.Purchased, u.BanReason
	writeJSON(w, 200, Obj{"ok": true, "user": info, "days": days, "videos": videos, "ledger": led})
}

func (a *App) hUserEvents(w http.ResponseWriter, r *http.Request, s *Sess) {
	day := r.URL.Query().Get("day")
	if !reDay.MatchString(day) {
		jsonErr(w, 400, "bad day")
		return
	}
	kvs, _ := a.st.Query(r.Context(), "userEvents/"+r.PathValue("id")+"/"+day, QueryOpts{Last: 300})
	out := []Obj{}
	for _, kv := range kvs {
		var o Obj
		if json.Unmarshal(kv.Val, &o) == nil {
			out = append(out, o)
		}
	}
	writeJSON(w, 200, Obj{"ok": true, "items": out})
}

func (a *App) hUserCredit(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Delta int64  `json:"delta"`
		Note  string `json:"note"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	id := r.PathValue("id")
	if u, _ := a.getUser(r.Context(), id); u == nil {
		jsonErr(w, 404, "user not found")
		return
	}
	if in.Delta == 0 || in.Delta > 1000000 || in.Delta < -1000000 {
		jsonErr(w, 400, "enter a non-zero amount (up to 1,000,000)")
		return
	}
	nb, err := a.adjustCredit(r.Context(), id, in.Delta, "admin", "by "+s.Admin.Username+": "+in.Note)
	if errors.Is(err, errInsufficient) {
		jsonErr(w, 400, "user does not have that many credits")
		return
	}
	if err != nil {
		jsonErr(w, 500, "could not update credits")
		return
	}
	a.audit(r, s, "credit_adjust", id, strconv.FormatInt(in.Delta, 10)+" "+in.Note)
	writeJSON(w, 200, Obj{"ok": true, "credit": nb})
}

func (a *App) hUserBan(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Banned bool   `json:"banned"`
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	id := r.PathValue("id")
	if u, _ := a.getUser(r.Context(), id); u == nil {
		jsonErr(w, 404, "user not found")
		return
	}
	upd := Obj{"banned": in.Banned, "banReason": clip(in.Reason, 200)}
	if !in.Banned {
		upd["banReason"] = nil
	}
	if err := a.st.Update(r.Context(), "users/"+id, upd); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "user_ban", id, strconv.FormatBool(in.Banned)+" "+in.Reason)
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hCredits(w http.ResponseWriter, r *http.Request, s *Sess) {
	from, to := rangeOf(r)
	ctx := r.Context()
	a.buf.Flush(ctx)
	sums, _ := a.sumStats(ctx, from, to)
	out := Obj{"ok": true, "from": from, "to": to, "sums": sums}
	if agg, err := a.actAgg(ctx, from, to); err == nil {
		for name, field := range map[string]string{"topEarners": "e", "topBuyers": "p"} {
			rows := a.rankUsers(ctx, agg, field)
			if len(rows) > 10 {
				rows = rows[:10]
			}
			out[name] = rows
		}
	} else {
		out["note"] = err.Error()
	}
	writeJSON(w, 200, out)
}

func (a *App) hShortener(w http.ResponseWriter, r *http.Request, s *Sess) {
	from, to := rangeOf(r)
	a.buf.Flush(r.Context())
	sums, series := a.sumStats(r.Context(), from, to)
	writeJSON(w, 200, Obj{"ok": true, "from": from, "to": to, "sums": sums, "series": series})
}

func (a *App) hShortenerSessions(w http.ResponseWriter, r *http.Request, s *Sess) {
	day, status, cursor := r.URL.Query().Get("day"), r.URL.Query().Get("status"), r.URL.Query().Get("cursor")
	if !reDay.MatchString(day) {
		day = today()
	}
	a.buf.Flush(r.Context())
	q := QueryOpts{Last: 41}
	if cursor != "" && reID.MatchString(cursor) {
		q.HasEnd, q.End = true, cursor
	}
	kvs, _ := a.st.Query(r.Context(), "ss/"+day, q)
	items, last := []Obj{}, ""
	for i := len(kvs) - 1; i >= 0 && len(items) < 20; i-- {
		last = kvs[i].Key
		if kvs[i].Key == cursor {
			continue
		}
		var ss EarnSess
		if json.Unmarshal(kvs[i].Val, &ss) != nil {
			continue
		}
		if status != "" && ss.Status != status {
			continue
		}
		items = append(items, Obj{"id": ss.ID, "dev": ss.Dev, "status": ss.Status, "created": ss.Created, "ip": ss.IP, "bip": ss.BIP,
			"bfp": ss.BFP, "bound": ss.Bound, "done": ss.Done, "result": ss.Result, "reward": ss.Reward, "prov": ss.Prov})
	}
	next := ""
	if len(kvs) > 20 {
		next = last
	}
	writeJSON(w, 200, Obj{"ok": true, "items": items, "next": next, "day": day})
}

func (a *App) hUPIStats(w http.ResponseWriter, r *http.Request, s *Sess) {
	from, to := rangeOf(r)
	ctx := r.Context()
	a.buf.Flush(ctx)
	sums, series := a.sumStats(ctx, from, to)
	accts := []Obj{}
	for _, u := range a.listRes(ctx, "upi") {
		row := Obj{"id": u["id"], "name": u["name"], "upiId": u["upiId"], "enabled": u["enabled"]}
		tot := map[string]int64{}
		kvs, _ := a.st.Query(ctx, "upiStats/"+str(u, "id"), QueryOpts{Start: from, HasStart: true, End: to, HasEnd: true})
		for _, kv := range kvs {
			var m map[string]int64
			if json.Unmarshal(kv.Val, &m) == nil {
				for k, v := range m {
					tot[k] += v
				}
			}
		}
		row["stats"] = tot
		accts = append(accts, row)
	}
	writeJSON(w, 200, Obj{"ok": true, "from": from, "to": to, "sums": sums, "series": series, "accounts": accts})
}

func (a *App) hCarouselStats(w http.ResponseWriter, r *http.Request, s *Sess) {
	from, to := rangeOf(r)
	a.buf.Flush(r.Context())
	out := Obj{}
	for _, c := range a.listRes(r.Context(), "carousel") {
		var total int64
		kvs, _ := a.st.Query(r.Context(), "carouselStats/"+str(c, "id"), QueryOpts{Start: from, HasStart: true, End: to, HasEnd: true})
		for _, kv := range kvs {
			var n int64
			if json.Unmarshal(kv.Val, &n) == nil {
				total += n
			}
		}
		out[str(c, "id")] = total
	}
	writeJSON(w, 200, Obj{"ok": true, "clicks": out})
}

// ---------------- logs ----------------

func (a *App) pageLogs(ctx context.Context, kind, from, to, cursor, aid string, limit int) ([]Obj, string) {
	days := daysBetween(from, to, 92)
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	cd, ck := "", ""
	if i := strings.IndexByte(cursor, '|'); i > 0 {
		cd, ck = cursor[:i], cursor[i+1:]
	}
	out := []Obj{}
	for _, d := range days {
		if cd != "" && d > cd {
			continue
		}
		q := QueryOpts{Last: limit + 2}
		if aid != "" {
			q.Last = 500
		}
		if d == cd && ck != "" {
			q.HasEnd, q.End = true, ck
		}
		kvs, err := a.st.Query(ctx, "logs/"+kind+"/"+d, q)
		if err != nil {
			break
		}
		for i := len(kvs) - 1; i >= 0; i-- {
			if d == cd && kvs[i].Key == ck {
				continue
			}
			var o Obj
			if json.Unmarshal(kvs[i].Val, &o) != nil || (aid != "" && str(o, "aid") != aid) {
				continue
			}
			o["_d"], o["_k"] = d, kvs[i].Key
			out = append(out, o)
			if len(out) > limit {
				break
			}
		}
		if len(out) > limit {
			break
		}
	}
	next := ""
	if len(out) > limit {
		next = str(out[limit-1], "_d") + "|" + str(out[limit-1], "_k")
		out = out[:limit]
	}
	return out, next
}

func (a *App) hLogs(w http.ResponseWriter, r *http.Request, s *Sess) {
	kind := r.PathValue("kind")
	switch kind {
	case "app", "site", "admin", "owner", "panel":
	default:
		jsonErr(w, 404, "unknown log")
		return
	}
	from, to := rangeOf(r)
	if r.URL.Query().Get("range") == "all" {
		from = dayAdd(to, -91)
	}
	a.buf.Flush(r.Context())
	cursor, aid := r.URL.Query().Get("cursor"), r.URL.Query().Get("aid")
	if aid != "" && !reID.MatchString(aid) {
		aid = ""
	}
	items, next := a.pageLogs(r.Context(), kind, from, to, cursor, aid, 20)
	writeJSON(w, 200, Obj{"ok": true, "items": items, "next": next})
}

// ---------------- admins & API keys ----------------

func (a *App) hAdminsList(w http.ResponseWriter, r *http.Request, s *Sess) {
	m, _ := dbGet[map[string]Admin](r.Context(), a.st, "admins")
	items := []Obj{}
	for _, ad := range m {
		items = append(items, Obj{"id": ad.ID, "username": ad.Username, "role": ad.Role, "totpOn": ad.TotpOn, "revoked": ad.Revoked,
			"created": ad.Created, "lastLogin": ad.LastLogin, "videos": ad.VideoCnt})
	}
	sort.Slice(items, func(i, j int) bool { return num(items[i], "created") < num(items[j], "created") })
	writeJSON(w, 200, Obj{"ok": true, "items": items})
}

func (a *App) hAdminCreate(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ad, err := a.createAdmin(r.Context(), in.Username, in.Password, "admin", s.Admin.ID)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	a.audit(r, s, "admin_create", ad.Username, "")
	writeJSON(w, 200, Obj{"ok": true, "id": ad.ID})
}

func (a *App) hAdminUpdate(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Revoked       *bool  `json:"revoked"`
		NewPassword   string `json:"newPassword"`
		Reset2FA      bool   `json:"reset2fa"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	id := r.PathValue("id")
	ad := a.adminByID(r.Context(), id)
	if ad == nil {
		jsonErr(w, 404, "admin not found")
		return
	}
	if ad.Role == "owner" && ad.ID != s.Admin.ID {
		jsonErr(w, 403, "the owner account cannot be changed by others")
		return
	}
	upd := Obj{}
	if in.Revoked != nil {
		if ad.Role == "owner" {
			jsonErr(w, 400, "the owner cannot be revoked")
			return
		}
		upd["revoked"] = *in.Revoked
	}
	if in.NewPassword != "" {
		if len(in.NewPassword) < 10 {
			jsonErr(w, 400, "password must be at least 10 characters")
			return
		}
		upd["passHash"] = hashPassword(in.NewPassword)
	}
	if in.Reset2FA {
		upd["totpOn"], upd["totpEnc"], upd["lastStep"] = false, nil, nil
	}
	if len(upd) == 0 {
		jsonErr(w, 400, "nothing to change")
		return
	}
	if err := a.st.Update(r.Context(), "admins/"+id, upd); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "admin_update", ad.Username, "")
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hAdminDetail(w http.ResponseWriter, r *http.Request, s *Sess) {
	id := r.PathValue("id")
	ad := a.adminByID(r.Context(), id)
	if ad == nil {
		jsonErr(w, 404, "admin not found")
		return
	}
	vids, _ := dbGet[map[string]int64](r.Context(), a.st, "adminVideos/"+id)
	items := []Obj{}
	for vid, ts := range vids {
		if e, ok := a.cat.get(vid); ok {
			items = append(items, Obj{"id": vid, "title": e.T, "thumb": e.H, "type": e.K, "created": ts})
		}
	}
	sort.Slice(items, func(i, j int) bool { return num(items[i], "created") > num(items[j], "created") })
	writeJSON(w, 200, Obj{"ok": true, "admin": Obj{"id": ad.ID, "username": ad.Username, "role": ad.Role, "revoked": ad.Revoked, "created": ad.Created, "lastLogin": ad.LastLogin},
		"videos": items, "total": len(items)})
}

type apiKeyRec struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hash     string `json:"hash"`
	Admin    string `json:"admin"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"lastUsed,omitempty"`
}

func (a *App) hAPIKeys(w http.ResponseWriter, r *http.Request, s *Sess) {
	m, _ := dbGet[map[string]apiKeyRec](r.Context(), a.st, "apikeys")
	items := []Obj{}
	for _, k := range m {
		items = append(items, Obj{"id": k.ID, "name": k.Name, "admin": k.Admin, "created": k.Created, "lastUsed": k.LastUsed})
	}
	sort.Slice(items, func(i, j int) bool { return num(items[i], "created") < num(items[j], "created") })
	writeJSON(w, 200, Obj{"ok": true, "items": items})
}

func (a *App) hAPIKeyCreate(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Name  string `json:"name"`
		Admin string `json:"admin"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ad := a.adminByID(r.Context(), in.Admin)
	if ad == nil || ad.Revoked || strings.TrimSpace(in.Name) == "" {
		jsonErr(w, 400, "give the key a name and pick an admin account")
		return
	}
	id, secret := randHex(5), randHex(24)
	rec := apiKeyRec{ID: id, Name: clip(in.Name, 60), Hash: sha256Hex(secret), Admin: ad.ID, Created: nowMs()}
	if err := a.st.Set(r.Context(), "apikeys/"+id, rec); err != nil {
		jsonErr(w, 500, "could not save")
		return
	}
	a.audit(r, s, "apikey_create", rec.Name, ad.Username)
	writeJSON(w, 200, Obj{"ok": true, "key": "kt_" + id + "." + secret, "note": "Copy it now. It is shown only once."})
}

func (a *App) hAPIKeyDelete(w http.ResponseWriter, r *http.Request, s *Sess) {
	id := r.PathValue("id")
	if !reID.MatchString(id) {
		jsonErr(w, 400, "bad id")
		return
	}
	_ = a.st.Delete(r.Context(), "apikeys/"+id)
	a.audit(r, s, "apikey_delete", id, "")
	writeJSON(w, 200, Obj{"ok": true})
}

// ---------------- bans, keys, system ----------------

func (a *App) hBans(w http.ResponseWriter, r *http.Request, s *Sess) {
	a.banMu.RLock()
	admins := []Obj{}
	seen := map[int64]bool{}
	for k, b := range a.banned {
		if seen[b.TS] {
			continue
		}
		seen[b.TS] = true
		admins = append(admins, Obj{"key": k, "ts": b.TS, "ip": b.IP, "fp": b.FP, "dev": b.Dev, "reason": b.Reason})
	}
	a.banMu.RUnlock()
	rl := []Obj{}
	for k, until := range a.rl.list() {
		rl = append(rl, Obj{"key": k, "until": until})
	}
	writeJSON(w, 200, Obj{"ok": true, "admin": admins, "rateLimit": rl})
}

func (a *App) hBanRemove(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Kind string `json:"kind"`
		Key  string `json:"key"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	ctx := r.Context()
	switch in.Kind {
	case "admin":
		a.banMu.Lock()
		rec, ok := a.banned[in.Key]
		if ok {
			delete(a.banned, "fp_"+rec.FP)
			delete(a.banned, "dev_"+rec.Dev)
			delete(a.banned, in.Key)
		}
		a.banMu.Unlock()
		if ok {
			if rec.FP != "" {
				_ = a.st.Delete(ctx, "bans/admin/fp_"+rec.FP)
			}
			if rec.Dev != "" {
				_ = a.st.Delete(ctx, "bans/admin/dev_"+rec.Dev)
			}
		}
		a.clearFail("fp:" + rec.FP)
	case "rl":
		a.rl.unban(in.Key)
		_ = a.st.Delete(ctx, "bans/rl/"+safeKey(in.Key))
		if strings.HasPrefix(in.Key, "adminip:") {
			a.clearFail("ip:" + strings.TrimPrefix(in.Key, "adminip:"))
		}
	default:
		jsonErr(w, 400, "unknown ban kind")
		return
	}
	a.audit(r, s, "ban_remove", in.Kind+":"+in.Key, "")
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hServerKey(w http.ResponseWriter, r *http.Request, s *Sess) {
	a.keyMu.RLock()
	defer a.keyMu.RUnlock()
	keys := []Obj{}
	for i, k := range a.srvKeys {
		keys = append(keys, Obj{"kid": k.Kid, "pub": b64(k.PubBytes), "current": i == 0})
	}
	writeJSON(w, 200, Obj{"ok": true, "keys": keys})
}

func (a *App) hServerKeyRotate(w http.ResponseWriter, r *http.Request, s *Sess) {
	if err := a.rotateServerKey(r.Context()); err != nil {
		jsonErr(w, 500, "could not rotate key")
		return
	}
	a.audit(r, s, "serverkey_rotate", "", "")
	a.hServerKey(w, r, s)
}

func (a *App) hSystem(w http.ResponseWriter, r *http.Request, s *Sess) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	used, max, hits, miss, n := a.cache.stats()
	writeJSON(w, 200, Obj{"ok": true, "uptimeSec": int64(time.Since(a.started).Seconds()), "goroutines": runtime.NumGoroutine(),
		"heapMB": ms.HeapAlloc >> 20, "db": a.cfg.DBMode, "videos": a.cat.size(),
		"cache": Obj{"usedKB": used >> 10, "maxMB": max >> 20, "hits": hits, "misses": miss, "entries": n},
		"inflight": atomic.LoadInt64(&a.inflight), "prod": a.cfg.Prod, "attestMode": a.sStr("security", "attestMode")})
}
