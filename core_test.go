package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"
)

func TestPBKDF2Vectors(t *testing.T) {
	got := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), 1, 32))
	if got != "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b" {
		t.Fatalf("pbkdf2 c=1: %s", got)
	}
	got = hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), 2, 32))
	if got != "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43" {
		t.Fatalf("pbkdf2 c=2: %s", got)
	}
	if !verifyPassword("correct horse", hashPassword("correct horse")) || verifyPassword("wrong", hashPassword("correct horse")) {
		t.Fatal("password hash round trip")
	}
}

func TestHKDFVector(t *testing.T) {
	ikm := make([]byte, 22)
	for i := range ikm {
		ikm[i] = 0x0b
	}
	salt := make([]byte, 13)
	for i := range salt {
		salt[i] = byte(i)
	}
	info := make([]byte, 10)
	for i := range info {
		info[i] = byte(0xf0 + i)
	}
	got := hex.EncodeToString(hkdfSHA256(ikm, salt, info, 42))
	if got != "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865" {
		t.Fatalf("hkdf: %s", got)
	}
}

func TestTOTPVector(t *testing.T) {
	secret := []byte("12345678901234567890")
	if hotp(secret, 1) != "287082" {
		t.Fatalf("hotp: %s", hotp(secret, 1))
	}
	now := time.Unix(59, 0)
	if _, ok := checkTOTP(secret, "287082", now, 0); !ok {
		t.Fatal("valid code rejected")
	}
	if _, ok := checkTOTP(secret, "287082", now, 1); ok {
		t.Fatal("replay accepted")
	}
}

func TestMemStoreBasics(t *testing.T) {
	ctx := context.Background()
	s := newMemStore("")
	_ = s.Set(ctx, "a/b", Obj{"x": 1})
	_ = s.Update(ctx, "", map[string]any{"c/d": Inc(2), "a/b/y": "hi"})
	_ = s.Update(ctx, "", map[string]any{"c/d": Inc(3)})
	if v, _ := dbGet[float64](ctx, s, "c/d"); v != 5 {
		t.Fatalf("increment: %v", v)
	}
	if _, ok := dbGet[Obj](ctx, s, "a/b"); !ok {
		t.Fatal("missing a/b")
	}
	_ = s.Delete(ctx, "a/b")
	if raw, _ := s.Get(ctx, "a"); string(raw) != "null" {
		t.Fatalf("empty parents must be pruned: %s", raw)
	}
	for _, k := range []string{"2026-01-01", "2026-01-03", "2026-01-02"} {
		_ = s.Set(ctx, "days/"+k, 1)
	}
	kvs, _ := s.Query(ctx, "days", QueryOpts{Start: "2026-01-02", HasStart: true, First: 5})
	if len(kvs) != 2 || kvs[0].Key != "2026-01-02" {
		t.Fatalf("query: %+v", kvs)
	}
}

func TestCASNeverGoesNegative(t *testing.T) {
	ctx := context.Background()
	s := newMemStore("")
	_ = s.Set(ctx, "users/u/credit", 10)
	done := make(chan bool, 50)
	for i := 0; i < 50; i++ {
		go func() {
			err := s.CAS(ctx, "users/u/credit", func(old json.RawMessage) (any, error) {
				var cur float64
				_ = json.Unmarshal(old, &cur)
				if cur < 1 {
					return nil, errInsufficient
				}
				return cur - 1, nil
			})
			done <- err == nil
		}()
	}
	okCount := 0
	for i := 0; i < 50; i++ {
		if <-done {
			okCount++
		}
	}
	if okCount != 10 {
		t.Fatalf("exactly 10 spends must succeed, got %d", okCount)
	}
}

func TestLRUEvictsLeastRecentlyUsed(t *testing.T) {
	c := newLRU(4096)
	c.put("a\x00g", make([]byte, 600), time.Minute)
	c.put("b\x00g", make([]byte, 600), time.Minute)
	c.get("a\x00g")
	for i := 0; i < 6; i++ {
		c.put(string(rune('c'+i))+"\x00g", make([]byte, 600), time.Minute)
	}
	if _, ok := c.get("b\x00g"); ok {
		t.Fatal("least recently used entry should be evicted first")
	}
	c.invalidate("a")
	if _, ok := c.get("a\x00g"); ok {
		t.Fatal("invalidate failed")
	}
}

func TestLimiterBans(t *testing.T) {
	l := newLimiter()
	for i := 0; i < 3; i++ {
		l.hit("k", 2, 60000, 1, 60000)
	}
	if ok, _ := l.hit("k", 2, 60000, 1, 60000); ok {
		t.Fatal("must be banned after a violation")
	}
}

func TestSanitizeImageRejectsGarbage(t *testing.T) {
	if _, err := sanitizeImage([]byte("<?php echo 1; ?>")); err == nil {
		t.Fatal("non-image accepted")
	}
}
