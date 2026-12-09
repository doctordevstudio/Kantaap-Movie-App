package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	mrand "math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type saJSON struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// fbStore talks to Firebase Realtime Database over REST using a service-account OAuth token.
type fbStore struct {
	base     string
	hc       *http.Client
	sa       saJSON
	key      *rsa.PrivateKey
	tokenURL string
	mu       sync.Mutex
	tok      string
	exp      time.Time
	sem      chan struct{}
}

func newFBStore(base string, saRaw []byte) (*fbStore, error) {
	var sa saJSON
	if err := json.Unmarshal(saRaw, &sa); err != nil {
		return nil, fmt.Errorf("service account JSON: %w", err)
	}
	blk, _ := pem.Decode([]byte(sa.PrivateKey))
	if blk == nil {
		return nil, errors.New("service account JSON: private_key is not valid PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("service account private key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("service account key is not RSA")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &fbStore{
		base: strings.TrimRight(base, "/"), sa: sa, key: rk, tokenURL: sa.TokenURI,
		hc:  &http.Client{Timeout: 15 * time.Second},
		sem: make(chan struct{}, 24),
	}, nil
}

func (f *fbStore) clearToken() {
	f.mu.Lock()
	f.tok = ""
	f.mu.Unlock()
}

func (f *fbStore) token(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tok != "" && time.Now().Before(f.exp.Add(-2*time.Minute)) {
		return f.tok, nil
	}
	now := time.Now().Unix()
	hdr := b64u([]byte(`{"alg":"RS256","typ":"JWT"}`))
	cl, _ := json.Marshal(map[string]any{
		"iss": f.sa.ClientEmail, "aud": f.tokenURL, "iat": now, "exp": now + 3600,
		"scope": "https://www.googleapis.com/auth/firebase.database https://www.googleapis.com/auth/userinfo.email",
	})
	signing := hdr + "." + b64u(cl)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {signing + "." + b64u(sig)},
	}
	req, err := http.NewRequestWithContext(ctx, "POST", f.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("oauth token: %d %s", resp.StatusCode, clip(string(data), 200))
	}
	var tr struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(data, &tr); err != nil || tr.AccessToken == "" {
		return "", errors.New("oauth token: bad response")
	}
	f.tok = tr.AccessToken
	f.exp = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	return f.tok, nil
}

func (f *fbStore) do(ctx context.Context, method, path string, q url.Values, body []byte, hdr map[string]string) ([]byte, http.Header, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	select {
	case f.sem <- struct{}{}:
		defer func() { <-f.sem }()
	case <-ctx.Done():
		return nil, nil, 0, ctx.Err()
	}
	var lastErr error = errors.New("firebase: request failed")
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, 0, ctx.Err()
			case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
			}
		}
		tok, err := f.token(ctx)
		if err != nil {
			lastErr = err
			continue
		}
		u := f.base + "/" + strings.Trim(path, "/") + ".json"
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, nil, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := f.hc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == 401:
			f.clearToken()
			lastErr = fmt.Errorf("firebase %s: 401 %s", path, clip(string(data), 120))
			continue
		case resp.StatusCode == 412:
			return data, resp.Header, 412, nil
		case resp.StatusCode >= 500 || resp.StatusCode == 429:
			lastErr = fmt.Errorf("firebase %s %s: %d", method, path, resp.StatusCode)
			continue
		case resp.StatusCode >= 400:
			return nil, resp.Header, resp.StatusCode, fmt.Errorf("firebase %s %s: %d %s", method, path, resp.StatusCode, clip(string(data), 200))
		}
		return data, resp.Header, resp.StatusCode, nil
	}
	return nil, nil, 0, lastErr
}

func (f *fbStore) Get(ctx context.Context, path string) (json.RawMessage, error) {
	b, _, _, err := f.do(ctx, "GET", path, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return json.RawMessage("null"), nil
	}
	return b, nil
}

func (f *fbStore) Query(ctx context.Context, path string, q QueryOpts) ([]KV, error) {
	v := url.Values{}
	v.Set("orderBy", `"$key"`)
	if q.HasStart {
		b, _ := json.Marshal(q.Start)
		v.Set("startAt", string(b))
	}
	if q.HasEnd {
		b, _ := json.Marshal(q.End)
		v.Set("endAt", string(b))
	}
	if q.First > 0 {
		v.Set("limitToFirst", strconv.Itoa(q.First))
	} else if q.Last > 0 {
		v.Set("limitToLast", strconv.Itoa(q.Last))
	}
	body, _, _, err := f.do(ctx, "GET", path, v, nil, nil)
	if err != nil {
		return nil, err
	}
	if t := bytes.TrimSpace(body); len(t) == 0 || string(t) == "null" {
		return nil, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	kvs := make([]KV, 0, len(m))
	for k, val := range m {
		kvs = append(kvs, KV{Key: k, Val: val})
	}
	return queryKVs(kvs, q), nil
}

func (f *fbStore) Set(ctx context.Context, path string, v any) error {
	if v == nil {
		return f.Delete(ctx, path)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, _, _, err = f.do(ctx, "PUT", path, url.Values{"print": {"silent"}}, b, nil)
	return err
}

func (f *fbStore) Update(ctx context.Context, path string, m map[string]any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, _, _, err = f.do(ctx, "PATCH", path, url.Values{"print": {"silent"}}, b, nil)
	return err
}

func (f *fbStore) Push(ctx context.Context, path string, v any) (string, error) {
	id := pushID()
	return id, f.Set(ctx, strings.Trim(path, "/")+"/"+id, v)
}

func (f *fbStore) Delete(ctx context.Context, path string) error {
	_, _, _, err := f.do(ctx, "DELETE", path, url.Values{"print": {"silent"}}, nil, nil)
	return err
}

func (f *fbStore) CAS(ctx context.Context, path string, fn func(json.RawMessage) (any, error)) error {
	for i := 0; i < 8; i++ {
		data, hdr, _, err := f.do(ctx, "GET", path, nil, nil, map[string]string{"X-Firebase-ETag": "true"})
		if err != nil {
			return err
		}
		etag := hdr.Get("ETag")
		if len(bytes.TrimSpace(data)) == 0 {
			data = []byte("null")
		}
		nv, err := fn(json.RawMessage(data))
		if errors.Is(err, errNoWrite) {
			return nil
		}
		if err != nil {
			return err
		}
		var code int
		if nv == nil {
			_, _, code, err = f.do(ctx, "DELETE", path, url.Values{"print": {"silent"}}, nil, map[string]string{"if-match": etag})
		} else {
			b, e := json.Marshal(nv)
			if e != nil {
				return e
			}
			_, _, code, err = f.do(ctx, "PUT", path, url.Values{"print": {"silent"}}, b, map[string]string{"if-match": etag})
		}
		if err != nil {
			return err
		}
		if code != 412 {
			return nil
		}
		time.Sleep(time.Duration(10+mrand.Intn(40)) * time.Millisecond)
	}
	return errors.New("database contention, try again")
}
