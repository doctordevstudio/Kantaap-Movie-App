package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	_ "image/gif"
	_ "image/png"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func orderPath(oid string) string { return "orders/" + dayOf(idTime(oid)) + "/" + oid }

func (a *App) loadOrder(ctx context.Context, oid string) (*Order, bool) {
	if !reID.MatchString(oid) || len(oid) != 20 {
		return nil, false
	}
	o, ok := dbGet[Order](ctx, a.raw, orderPath(oid))
	return &o, ok
}

func (a *App) pickUPI(ctx context.Context, want string) (Obj, bool) {
	list := a.enabledRes(ctx, "upi", nil)
	if want != "" {
		for _, u := range list {
			if str(u, "id") == want {
				return u, true
			}
		}
	}
	if len(list) == 0 {
		return nil, false
	}
	total := 0
	for _, u := range list {
		w := int(num(u, "weight"))
		if w < 1 {
			w = 1
		}
		total += w
	}
	n := (int(randBytes(1)[0])<<8 | int(randBytes(1)[0])) % total
	for _, u := range list {
		w := int(num(u, "weight"))
		if w < 1 {
			w = 1
		}
		if n < w {
			return u, true
		}
		n -= w
	}
	return list[0], true
}

func upiURI(o *Order) string {
	return "upi://pay?pa=" + url.QueryEscape(o.UPI) + "&pn=" + url.QueryEscape(o.UPIName) + "&am=" + strconv.FormatInt(o.Amount, 10) +
		"&cu=INR&tn=" + url.QueryEscape("Order "+o.ID[12:18])
}

func orderView(o *Order) Obj {
	return Obj{"orderId": o.ID, "status": o.Status, "reason": o.Reason, "amount": o.Amount, "credits": o.Credits, "planName": o.PlanName,
		"upiId": o.UPI, "upiName": o.UPIName, "upiUri": upiURI(o), "expiresAt": o.Exp, "shot": o.Shot, "created": o.Created}
}

func (a *App) appPurchaseCreate(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		PlanID string `json:"planId"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	plan, ok := dbGet[Obj](ctx, a.st, "res/plans/"+in.PlanID)
	if !ok || !reID.MatchString(in.PlanID) || !flag(plan, "enabled") {
		return nil, aerr("not_found", "This plan is not available")
	}
	u := c.Dev
	open := 0
	if kvs, err := a.st.Query(ctx, "userOrders/"+u.ID, QueryOpts{Last: 10}); err == nil {
		for _, kv := range kvs {
			if o, ok := a.loadOrder(ctx, kv.Key); ok && o.Status == "awaiting" && nowMs() < o.Exp {
				open++
			}
		}
	}
	if m := a.sInt("credits", "maxOpenOrders"); m > 0 && open >= m {
		return nil, aerr("too_many_orders", "Finish or wait for your open payments first.")
	}
	acct, ok := a.pickUPI(ctx, str(plan, "upi"))
	if !ok {
		return nil, aerr("no_upi", "Payments are not available right now.")
	}
	now := nowMs()
	o := Order{ID: pushID(), Dev: u.ID, Plan: in.PlanID, PlanName: str(plan, "name"), Amount: int64(num(plan, "price")), Credits: int64(num(plan, "credits")),
		UPI: str(acct, "upiId"), UPIName: str(acct, "name"), UPIAcct: str(acct, "id"), Chat: str(acct, "chatId"), Status: "awaiting",
		Created: now, Exp: now + int64(a.sInt("credits", "orderExpiryMin"))*60000, IP: c.IP}
	if err := a.st.Set(ctx, orderPath(o.ID), o); err != nil {
		return nil, aerr("server_busy", "Please try again")
	}
	_ = a.st.Set(ctx, "userOrders/"+u.ID+"/"+o.ID, dayOf(now))
	a.openOrders.Store(o.ID, o.Exp)
	a.orderStat(&o, "ord_created", 1)
	a.notifyOrder(o, "🧾 New payment request", nil)
	return orderView(&o), nil
}

func (a *App) orderStat(o *Order, metric string, n int64) {
	day := dayOf(idTime(o.ID))
	a.statOn(day, metric, n)
	if o.UPIAcct != "" {
		a.buf.Inc("upiStats/"+o.UPIAcct+"/"+day+"/"+metric, n)
	}
}

func scaleDown(src image.Image, max int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return src
	}
	nw, nh := max, h*max/w
	if h > w {
		nh, nw = max, w*max/h
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			dst.Set(x, y, src.At(b.Min.X+x*w/nw, sy))
		}
	}
	return dst
}

// sanitizeImage proves the upload is a real PNG/JPEG/GIF image, then re-encodes it as a small JPEG.
// Nothing from the original file (metadata, trailing data, polyglot payloads) survives.
func sanitizeImage(raw []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("this is not a valid image. Upload a PNG or JPEG screenshot")
	}
	if cfg.Width < 50 || cfg.Height < 50 || cfg.Width*cfg.Height > 40000000 {
		return nil, errors.New("image dimensions are not acceptable")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("this image could not be read")
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, scaleDown(img, 1600), &jpeg.Options{Quality: 80}); err != nil {
		return nil, errors.New("this image could not be processed")
	}
	return out.Bytes(), nil
}

func (a *App) appPurchaseUpload(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		OrderID string `json:"orderId"`
		Image   string `json:"image"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	o, ok := a.loadOrder(ctx, in.OrderID)
	if !ok || o.Dev != c.Dev.ID {
		return nil, aerr("not_found", "Order not found")
	}
	if o.Status != "awaiting" {
		return nil, aerr("bad_state", "This order can no longer accept a screenshot")
	}
	if nowMs() > o.Exp {
		return nil, aerr("expired", "The payment window has ended. Start a new payment.")
	}
	maxBytes := a.sInt("credits", "maxShotMB") * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 5 << 20
	}
	if len(in.Image) > maxBytes*4/3+16 {
		return nil, aerr("too_large", "The screenshot must be smaller than "+itoa(maxBytes>>20)+" MB")
	}
	raw, err := unb64(in.Image)
	if err != nil || len(raw) == 0 || len(raw) > maxBytes {
		return nil, aerr("bad_image", "Invalid image")
	}
	select {
	case a.imgSem <- struct{}{}:
		defer func() { <-a.imgSem }()
	case <-time.After(10 * time.Second):
		return nil, aerr("server_busy", "Please try again in a moment")
	}
	jpg, err := sanitizeImage(raw)
	if err != nil {
		return nil, aerr("bad_image", err.Error())
	}
	day := dayOf(idTime(o.ID))
	if err := a.st.Set(ctx, "orderShots/"+day+"/"+o.ID, b64(jpg)); err != nil {
		return nil, aerr("server_busy", "Please try again")
	}
	won := false
	err = a.st.CAS(ctx, orderPath(o.ID), func(old json.RawMessage) (any, error) {
		won = false
		var cur Order
		if string(old) == "null" || json.Unmarshal(old, &cur) != nil || cur.Status != "awaiting" {
			return nil, errNoWrite
		}
		cur.Status, cur.Shot, cur.ShotAt = "submitted", true, nowMs()
		o = &cur
		won = true
		return cur, nil
	})
	if err != nil || !won {
		return nil, aerr("bad_state", "This order can no longer accept a screenshot")
	}
	a.openOrders.Delete(o.ID)
	a.orderStat(o, "ord_pending", 1)
	a.notifyOrder(*o, "📸 Payment screenshot received", jpg)
	return orderView(o), nil
}

func (a *App) appPurchaseStatus(ctx context.Context, c *appCtx) (any, *appErr) {
	var in struct {
		OrderID string `json:"orderId"`
	}
	if e := decodeBody(c, &in); e != nil {
		return nil, e
	}
	o, ok := a.loadOrder(ctx, in.OrderID)
	if !ok || o.Dev != c.Dev.ID {
		return nil, aerr("not_found", "Order not found")
	}
	if o.Status == "awaiting" && nowMs() > o.Exp {
		o.Status = "expired"
	}
	return orderView(o), nil
}

func (a *App) appPurchaseList(ctx context.Context, c *appCtx) (any, *appErr) {
	items := []Obj{}
	kvs, _ := a.st.Query(ctx, "userOrders/"+c.Dev.ID, QueryOpts{Last: 10})
	for i := len(kvs) - 1; i >= 0; i-- {
		if o, ok := a.loadOrder(ctx, kvs[i].Key); ok {
			if o.Status == "awaiting" && nowMs() > o.Exp {
				o.Status = "expired"
			}
			items = append(items, orderView(o))
		}
	}
	return Obj{"items": items}, nil
}

// decideOrder approves or fails a submitted order exactly once (admin panel and Telegram share it).
func (a *App) decideOrder(ctx context.Context, oid string, approve bool, by, reason string) (*Order, error) {
	var ord Order
	var prev string
	won := false
	err := a.st.CAS(ctx, orderPath(oid), func(old json.RawMessage) (any, error) {
		won = false
		if string(old) == "null" || json.Unmarshal(old, &ord) != nil {
			return nil, errNotFound
		}
		prev = ord.Status
		if prev != "submitted" && !(prev == "awaiting" && !approve) {
			return nil, errNoWrite
		}
		ord.Status, ord.Decided, ord.By, ord.Reason = "failed", nowMs(), by, clip(reason, 200)
		if approve {
			ord.Status, ord.Reason = "approved", ""
		}
		won = true
		return ord, nil
	})
	if errors.Is(err, errNotFound) {
		return nil, errors.New("order not found")
	}
	if err != nil {
		return nil, errors.New("could not update the order, try again")
	}
	if !won {
		return nil, errors.New("this order was already decided or has no screenshot yet")
	}
	a.openOrders.Delete(oid)
	if prev == "submitted" {
		a.orderStat(&ord, "ord_pending", -1)
	}
	if approve {
		if _, err := a.adjustCredit(ctx, ord.Dev, ord.Credits, "purchase", "order "+oid); err != nil {
			logf("approve credit failed for %s: %v", oid, err)
			_ = a.st.Update(ctx, orderPath(oid), Obj{"status": "submitted", "decided": nil, "by": nil})
			a.orderStat(&ord, "ord_pending", 1)
			return nil, errors.New("could not add credits, the order is still pending")
		}
		a.orderStat(&ord, "ord_ok", 1)
		a.orderStat(&ord, "money_ok", ord.Amount)
	} else {
		a.orderStat(&ord, "ord_fail", 1)
	}
	return &ord, nil
}

func (a *App) sweepOrders() {
	now := nowMs()
	a.openOrders.Range(func(k, v any) bool {
		exp, ok := v.(int64)
		if !ok || now <= exp {
			return true
		}
		oid := k.(string)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var o Order
		won := false
		_ = a.st.CAS(ctx, orderPath(oid), func(old json.RawMessage) (any, error) {
			won = false
			if string(old) == "null" || json.Unmarshal(old, &o) != nil || o.Status != "awaiting" {
				return nil, errNoWrite
			}
			o.Status = "expired"
			won = true
			return o, nil
		})
		cancel()
		if won {
			a.orderStat(&o, "ord_expired", 1)
		}
		a.openOrders.Delete(k)
		return true
	})
}

func (a *App) rebuildOpenOrders(ctx context.Context) {
	for _, d := range []string{today(), dayAdd(today(), -1)} {
		kvs, err := a.raw.Query(ctx, "orders/"+d, QueryOpts{})
		if err != nil {
			continue
		}
		for _, kv := range kvs {
			var o Order
			if json.Unmarshal(kv.Val, &o) == nil && o.Status == "awaiting" {
				a.openOrders.Store(o.ID, o.Exp)
			}
		}
	}
}

// ---------------- admin ----------------

func (a *App) hOrders(w http.ResponseWriter, r *http.Request, s *Sess) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 1 || days > 14 {
		days = 3
	}
	status := r.URL.Query().Get("status")
	a.buf.Flush(r.Context())
	items := []Obj{}
	for i := 0; i < days; i++ {
		d := dayAdd(today(), -i)
		kvs, _ := a.st.Query(r.Context(), "orders/"+d, QueryOpts{Last: 300})
		for _, kv := range kvs {
			var o Order
			if json.Unmarshal(kv.Val, &o) != nil || (status != "" && o.Status != status) {
				continue
			}
			if o.Status == "awaiting" && nowMs() > o.Exp {
				o.Status = "expired"
			}
			items = append(items, Obj{"id": o.ID, "dev": o.Dev, "ip": o.IP, "plan": o.PlanName, "amount": o.Amount, "credits": o.Credits, "upi": o.UPI,
				"status": o.Status, "created": o.Created, "shot": o.Shot, "reason": o.Reason, "by": o.By})
		}
	}
	sort.Slice(items, func(i, j int) bool { return str(items[i], "id") > str(items[j], "id") })
	writeJSON(w, 200, Obj{"ok": true, "items": items})
}

func (a *App) hOrderShot(w http.ResponseWriter, r *http.Request, s *Sess) {
	oid := r.PathValue("id")
	if !reID.MatchString(oid) || len(oid) != 20 {
		http.NotFound(w, r)
		return
	}
	enc, ok := dbGet[string](r.Context(), a.st, "orderShots/"+dayOf(idTime(oid))+"/"+oid)
	raw, err := unb64(enc)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(raw)
}

func (a *App) hOrderApprove(w http.ResponseWriter, r *http.Request, s *Sess) {
	o, err := a.decideOrder(r.Context(), r.PathValue("id"), true, "panel:"+s.Admin.Username, "")
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	a.audit(r, s, "order_approve", o.ID, strconv.FormatInt(o.Amount, 10))
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hOrderFail(w http.ResponseWriter, r *http.Request, s *Sess) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, 2048, &in) {
		return
	}
	if strings.TrimSpace(in.Reason) == "" {
		jsonErr(w, 400, "enter a reason")
		return
	}
	o, err := a.decideOrder(r.Context(), r.PathValue("id"), false, "panel:"+s.Admin.Username, in.Reason)
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	a.audit(r, s, "order_fail", o.ID, in.Reason)
	writeJSON(w, 200, Obj{"ok": true})
}
