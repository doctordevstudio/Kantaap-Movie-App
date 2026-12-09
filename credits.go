package main

import (
	"context"
	"encoding/json"
	"errors"
)

var errInsufficient = errors.New("insufficient credits")

func (a *App) lock(id string) func() {
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h = (h ^ uint32(id[i])) * 16777619
	}
	m := &a.locks[h%256]
	m.Lock()
	return m.Unlock
}

func (a *App) getUser(ctx context.Context, id string) (*User, error) {
	if !reID.MatchString(id) {
		return nil, nil
	}
	u, ok, err := dbGetE[User](ctx, a.st, "users/"+id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return &u, nil
}

// adjustCredit is the ONLY place a balance changes. It uses an optimistic transaction on the
// credit leaf so concurrent requests can never overspend or lose an update.
// typ: earn | purchase | play | download | admin | refund
func (a *App) adjustCredit(ctx context.Context, id string, delta int64, typ, note string) (int64, error) {
	var nb int64
	err := a.st.CAS(ctx, "users/"+id+"/credit", func(old json.RawMessage) (any, error) {
		var cur float64
		if s := string(old); s != "null" && s != "" {
			if err := json.Unmarshal(old, &cur); err != nil {
				return nil, err
			}
		}
		nb = int64(cur) + delta
		if nb < 0 {
			return nil, errInsufficient
		}
		return nb, nil
	})
	if err != nil {
		return 0, err
	}
	// the ledger is written synchronously: it is the audit trail for money-like data
	_ = a.st.Set(ctx, "ledger/"+id+"/"+pushID(), Obj{"ts": nowMs(), "t": typ, "a": delta, "b": nb, "n": clip(note, 200)})
	switch typ {
	case "earn":
		a.stat("earn_credits", delta)
		a.act(id, "e", delta)
		a.buf.Inc("users/"+id+"/earned", delta)
	case "purchase":
		a.stat("purchase_credits", delta)
		a.act(id, "p", delta)
		a.buf.Inc("users/"+id+"/purchased", delta)
	case "play", "download":
		a.stat("spent_credits", -delta)
	case "admin":
		a.stat("admin_credits", delta)
	}
	return nb, nil
}
