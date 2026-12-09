package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Quality struct {
	Label  string `json:"label"`
	Height int    `json:"height"`
	URL    string `json:"url"`
	Ext    string `json:"ext,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Kind   string `json:"kind,omitempty"` // mp4 | hls
}

// Resolved is the contract of the separate yt-dlp resolver service (see docs/RESOLVER_CONTRACT.md).
type Resolved struct {
	OK          bool              `json:"ok"`
	Error       string            `json:"error,omitempty"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Thumbnail   string            `json:"thumbnail"`
	Duration    int               `json:"duration"`
	Master      string            `json:"master"`
	Play        string            `json:"play"`
	Download    string            `json:"download"`
	Qualities   []Quality         `json:"qualities"`
	Headers     map[string]string `json:"headers,omitempty"`
	Expires     int64             `json:"expires,omitempty"`
}

var errResolverOff = errors.New("resolver is not configured")

// resolve asks the resolver service for playable/downloadable URLs. mode: play | download | info.
func (a *App) resolve(ctx context.Context, link, mode string) (*Resolved, error) {
	base, secret := a.sStr("resolver", "url"), a.sStr("resolver", "secret")
	if base == "" || secret == "" {
		return nil, errResolverOff
	}
	select {
	case a.resSem <- struct{}{}:
		defer func() { <-a.resSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	to := time.Duration(a.sInt("resolver", "timeoutSec")) * time.Second
	if to < 3*time.Second || to > 60*time.Second {
		to = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()
	body, _ := json.Marshal(Obj{"url": link, "mode": mode})
	var lastErr error = errors.New("resolver failed")
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/resolve", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Secret", secret)
		resp, err := a.hc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("resolver status %d", resp.StatusCode)
			continue
		}
		var out Resolved
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, errors.New("resolver returned invalid JSON")
		}
		if !out.OK {
			if out.Error == "" {
				out.Error = "could not resolve this link"
			}
			return nil, errors.New(clip(out.Error, 200))
		}
		return cleanResolved(&out), nil
	}
	return nil, lastErr
}

func cleanResolved(r *Resolved) *Resolved {
	good := []Quality{}
	for _, q := range r.Qualities {
		if isHTTPURL(q.URL) {
			q.Label = clip(q.Label, 20)
			good = append(good, q)
		}
	}
	r.Qualities = good
	if !isHTTPURL(r.Master) {
		r.Master = ""
	}
	best := ""
	bh := -1
	for _, q := range good {
		if q.Height > bh {
			bh, best = q.Height, q.URL
		}
	}
	if !isHTTPURL(r.Play) {
		r.Play = r.Master
		if r.Play == "" {
			r.Play = best
		}
	}
	if !isHTTPURL(r.Download) {
		r.Download = best
	}
	if !isHTTPURL(r.Thumbnail) {
		r.Thumbnail = ""
	}
	r.Title, r.Description = clip(r.Title, 300), clip(r.Description, 2000)
	return r
}
