package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// KV is one child of a node.
type KV struct {
	Key string          `json:"k"`
	Val json.RawMessage `json:"v"`
}

// QueryOpts: children are always ordered by key.
type QueryOpts struct {
	Start, End string
	HasStart   bool
	HasEnd     bool
	First      int
	Last       int
}

// Inc is an atomic server-side increment (Firebase ServerValue.increment).
type Inc int64

func (i Inc) MarshalJSON() ([]byte, error) {
	return []byte(fmt.Sprintf(`{".sv":{"increment":%d}}`, int64(i))), nil
}

var errNoWrite = errors.New("no write")

// Store is the tiny database interface used by the whole backend.
type Store interface {
	Get(ctx context.Context, path string) (json.RawMessage, error)
	Query(ctx context.Context, path string, q QueryOpts) ([]KV, error)
	Set(ctx context.Context, path string, v any) error
	Update(ctx context.Context, path string, m map[string]any) error
	Push(ctx context.Context, path string, v any) (string, error)
	Delete(ctx context.Context, path string) error
	// CAS runs fn on the current value and writes the result only if nobody changed it meanwhile.
	// fn may return errNoWrite to abort without writing, or nil to delete.
	CAS(ctx context.Context, path string, fn func(old json.RawMessage) (any, error)) error
}

func queryKVs(kvs []KV, q QueryOpts) []KV {
	sort.Slice(kvs, func(i, j int) bool { return kvs[i].Key < kvs[j].Key })
	out := make([]KV, 0, len(kvs))
	for _, kv := range kvs {
		if q.HasStart && kv.Key < q.Start {
			continue
		}
		if q.HasEnd && kv.Key > q.End {
			continue
		}
		out = append(out, kv)
	}
	if q.First > 0 && len(out) > q.First {
		out = out[:q.First]
	}
	if q.Last > 0 && len(out) > q.Last {
		out = out[len(out)-q.Last:]
	}
	return out
}

func dbGetE[T any](ctx context.Context, s Store, path string) (T, bool, error) {
	var v T
	raw, err := s.Get(ctx, path)
	if err != nil {
		return v, false, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return v, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		var z T
		return z, false, err
	}
	return v, true, nil
}

// dbGet ignores errors (treats them as "not found"). Use dbGetE where outages matter.
func dbGet[T any](ctx context.Context, s Store, path string) (T, bool) {
	v, ok, _ := dbGetE[T](ctx, s, path)
	return v, ok
}

// ---------------- in-memory store (local mode, tests) ----------------

type memStore struct {
	mu    sync.RWMutex
	root  map[string]any
	file  string
	dirty bool
}

func newMemStore(file string) *memStore {
	m := &memStore{root: map[string]any{}, file: file}
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			var r map[string]any
			if json.Unmarshal(b, &r) == nil && r != nil {
				m.root = r
			}
		}
		go func() {
			t := time.NewTicker(3 * time.Second)
			for range t.C {
				m.flush()
			}
		}()
	}
	return m
}

func (m *memStore) flush() {
	if m.file == "" {
		return
	}
	m.mu.Lock()
	if !m.dirty {
		m.mu.Unlock()
		return
	}
	b, err := json.Marshal(m.root)
	m.dirty = false
	m.mu.Unlock()
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.file), 0o755)
	tmp := m.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, m.file)
	}
}

func splitPath(p string) []string {
	out := []string{}
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalize(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return stripNulls(out), nil
}

func stripNulls(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if y := stripNulls(x); y == nil {
				delete(t, k)
			} else {
				t[k] = y
			}
		}
		if len(t) == 0 {
			return nil
		}
		return t
	case []any:
		if len(t) == 0 {
			return nil
		}
		return t
	}
	return v
}

func (m *memStore) getNode(parts []string) any {
	var cur any = m.root
	for _, p := range parts {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = mm[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func (m *memStore) prune(parts []string) {
	for i := len(parts) - 1; i >= 1; i-- {
		pm, ok := m.getNode(parts[:i]).(map[string]any)
		if !ok || len(pm) > 0 {
			return
		}
		gp, ok := m.getNode(parts[:i-1]).(map[string]any)
		if !ok {
			return
		}
		delete(gp, parts[i-1])
	}
}

func (m *memStore) setNode(parts []string, v any) {
	if len(parts) == 0 {
		if mm, ok := v.(map[string]any); ok {
			m.root = mm
		} else {
			m.root = map[string]any{}
		}
		return
	}
	cur := m.root
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			if v == nil {
				return
			}
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	last := parts[len(parts)-1]
	if v == nil {
		delete(cur, last)
		m.prune(parts)
	} else {
		cur[last] = v
	}
}

func (m *memStore) applySet(parts []string, v any) {
	if mm, ok := v.(map[string]any); ok && len(mm) == 1 {
		if sv, ok := mm[".sv"].(map[string]any); ok {
			if inc, ok := sv["increment"].(float64); ok {
				cur, _ := m.getNode(parts).(float64)
				v = cur + inc
			}
		}
	}
	m.setNode(parts, v)
}

func (m *memStore) Get(ctx context.Context, path string) (json.RawMessage, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, err := json.Marshal(m.getNode(splitPath(path)))
	return b, err
}

func (m *memStore) Query(ctx context.Context, path string, q QueryOpts) ([]KV, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mm, ok := m.getNode(splitPath(path)).(map[string]any)
	if !ok {
		return nil, nil
	}
	kvs := make([]KV, 0, len(mm))
	for k, v := range mm {
		if q.HasStart && k < q.Start || q.HasEnd && k > q.End {
			continue
		}
		b, _ := json.Marshal(v)
		kvs = append(kvs, KV{Key: k, Val: b})
	}
	return queryKVs(kvs, q), nil
}

func (m *memStore) Set(ctx context.Context, path string, v any) error {
	nv, err := normalize(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applySet(splitPath(path), nv)
	m.dirty = true
	return nil
}

func (m *memStore) Update(ctx context.Context, path string, upd map[string]any) error {
	norm := make(map[string]any, len(upd))
	for k, v := range upd {
		nv, err := normalize(v)
		if err != nil {
			return err
		}
		norm[k] = nv
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	base := splitPath(path)
	for k, nv := range norm {
		parts := append(append([]string{}, base...), splitPath(k)...)
		m.applySet(parts, nv)
	}
	m.dirty = true
	return nil
}

func (m *memStore) Push(ctx context.Context, path string, v any) (string, error) {
	id := pushID()
	return id, m.Set(ctx, strings.Trim(path, "/")+"/"+id, v)
}

func (m *memStore) Delete(ctx context.Context, path string) error { return m.Set(ctx, path, nil) }

func (m *memStore) CAS(ctx context.Context, path string, fn func(json.RawMessage) (any, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	parts := splitPath(path)
	old, _ := json.Marshal(m.getNode(parts))
	nv, err := fn(old)
	if errors.Is(err, errNoWrite) {
		return nil
	}
	if err != nil {
		return err
	}
	n, err := normalize(nv)
	if err != nil {
		return err
	}
	m.applySet(parts, n)
	m.dirty = true
	return nil
}
