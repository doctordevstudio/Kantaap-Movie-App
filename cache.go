package main

import (
	"container/list"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cacheEnt struct {
	key  string
	val  []byte
	size int64
	exp  time.Time
}

// lru is a byte-size-limited least-recently-used cache. When the limit is reached the
// least recently used entries are deleted first.
type lru struct {
	mu         sync.Mutex
	max, used  int64
	ll         *list.List
	m          map[string]*list.Element
	hits, miss int64
}

func newLRU(maxBytes int64) *lru {
	return &lru{max: maxBytes, ll: list.New(), m: map[string]*list.Element{}}
}

func (c *lru) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.m[key]
	if !ok {
		c.miss++
		return nil, false
	}
	e := el.Value.(*cacheEnt)
	if time.Now().After(e.exp) {
		c.removeEl(el)
		c.miss++
		return nil, false
	}
	c.ll.MoveToFront(el)
	c.hits++
	return e.val, true
}

func (c *lru) removeEl(el *list.Element) {
	e := el.Value.(*cacheEnt)
	c.ll.Remove(el)
	delete(c.m, e.key)
	c.used -= e.size
}

func (c *lru) put(key string, val []byte, ttl time.Duration) {
	size := int64(len(val) + len(key) + 64)
	c.mu.Lock()
	defer c.mu.Unlock()
	if size > c.max/4 {
		return // never let one huge value flush the whole cache
	}
	if el, ok := c.m[key]; ok {
		c.removeEl(el)
	}
	c.m[key] = c.ll.PushFront(&cacheEnt{key: key, val: val, size: size, exp: time.Now().Add(ttl)})
	c.used += size
	for c.used > c.max {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeEl(back)
	}
}

// invalidate drops every entry whose path overlaps the written path.
func (c *lru) invalidate(path string) {
	path = strings.Trim(path, "/")
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, el := range c.m {
		p := key
		if i := strings.IndexByte(key, 0); i >= 0 {
			p = key[:i]
		}
		if p == path || path == "" || p == "" || strings.HasPrefix(p, path+"/") || strings.HasPrefix(path, p+"/") {
			c.removeEl(el)
		}
	}
}

func (c *lru) stats() (used, max, hits, miss int64, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used, c.max, c.hits, c.miss, len(c.m)
}

// cachedStore adds read-through caching to any Store. Writes invalidate overlapping paths.
type cachedStore struct {
	in Store
	c  *lru
}

func ttlFor(path string) time.Duration {
	switch {
	case strings.HasPrefix(path, "users/"), strings.HasPrefix(path, "orders/"), strings.HasPrefix(path, "ss/"), strings.HasPrefix(path, "ledger/"), strings.HasPrefix(path, "unlock/"):
		return 4 * time.Second
	case strings.HasPrefix(path, "logs/"), strings.HasPrefix(path, "stats/"), strings.HasPrefix(path, "act/"):
		return 15 * time.Second
	}
	return 90 * time.Second
}

func (s *cachedStore) Get(ctx context.Context, path string) (json.RawMessage, error) {
	path = strings.Trim(path, "/")
	key := path + "\x00g"
	if v, ok := s.c.get(key); ok {
		return v, nil
	}
	raw, err := s.in.Get(ctx, path)
	if err != nil {
		return nil, err
	}
	s.c.put(key, raw, ttlFor(path))
	return raw, nil
}

func (s *cachedStore) Query(ctx context.Context, path string, q QueryOpts) ([]KV, error) {
	path = strings.Trim(path, "/")
	key := path + "\x00q" + q.Start + "|" + q.End + "|" + strconv.Itoa(q.First) + "|" + strconv.Itoa(q.Last) + "|" + strconv.FormatBool(q.HasStart) + strconv.FormatBool(q.HasEnd)
	if v, ok := s.c.get(key); ok {
		var kvs []KV
		if json.Unmarshal(v, &kvs) == nil {
			return kvs, nil
		}
	}
	kvs, err := s.in.Query(ctx, path, q)
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(kvs); err == nil {
		s.c.put(key, b, ttlFor(path))
	}
	return kvs, nil
}

func (s *cachedStore) Set(ctx context.Context, path string, v any) error {
	err := s.in.Set(ctx, path, v)
	s.c.invalidate(path)
	return err
}

func (s *cachedStore) Update(ctx context.Context, path string, m map[string]any) error {
	err := s.in.Update(ctx, path, m)
	for k := range m {
		s.c.invalidate(strings.Trim(path, "/") + "/" + k)
	}
	return err
}

func (s *cachedStore) Push(ctx context.Context, path string, v any) (string, error) {
	id, err := s.in.Push(ctx, path, v)
	s.c.invalidate(path)
	return id, err
}

func (s *cachedStore) Delete(ctx context.Context, path string) error {
	err := s.in.Delete(ctx, path)
	s.c.invalidate(path)
	return err
}

func (s *cachedStore) CAS(ctx context.Context, path string, fn func(json.RawMessage) (any, error)) error {
	err := s.in.CAS(ctx, path, fn)
	s.c.invalidate(path)
	return err
}
