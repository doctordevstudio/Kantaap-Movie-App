package main

import (
	"context"
	"sync"
	"time"
)

// Buf batches counters, small writes and logs so Firebase sees few, larger requests.
type Buf struct {
	st   Store
	mu   sync.Mutex
	inc  map[string]int64
	sets map[string]any
}

func newBuf(st Store) *Buf {
	return &Buf{st: st, inc: map[string]int64{}, sets: map[string]any{}}
}

func (b *Buf) Inc(path string, n int64) {
	b.mu.Lock()
	b.inc[path] += n
	b.mu.Unlock()
}

func (b *Buf) Set(path string, v any) {
	b.mu.Lock()
	b.sets[path] = v
	b.mu.Unlock()
}

// Log appends one record under logs/{kind}/{today}/{pushID}.
func (b *Buf) Log(kind string, v any) {
	b.Set("logs/"+kind+"/"+today()+"/"+pushID(), v)
}

func (b *Buf) Flush(ctx context.Context) {
	b.mu.Lock()
	inc, sets := b.inc, b.sets
	b.inc, b.sets = map[string]int64{}, map[string]any{}
	b.mu.Unlock()
	if len(inc)+len(sets) == 0 {
		return
	}
	part := map[string]any{}
	flush := func() {
		if len(part) == 0 {
			return
		}
		if err := b.st.Update(ctx, "", part); err != nil {
			logf("buffer flush failed (%d entries re-queued): %v", len(part), err)
			for k, v := range part {
				if n, ok := v.(Inc); ok {
					b.Inc(k, int64(n))
				} else if len(b.sets) < 50000 {
					b.Set(k, v)
				}
			}
		}
		part = map[string]any{}
	}
	for k, v := range sets {
		part[k] = v
		if len(part) >= 300 {
			flush()
		}
	}
	for k, n := range inc {
		part[k] = Inc(n)
		if len(part) >= 300 {
			flush()
		}
	}
	flush()
}

func (b *Buf) run() {
	t := time.NewTicker(4 * time.Second)
	for range t.C {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		b.Flush(ctx)
		cancel()
	}
}

// stat increments a daily counter (dashboard metrics).
func (a *App) stat(metric string, n int64) { a.buf.Inc("stats/d/"+today()+"/"+metric, n) }

// statOn increments a daily counter for a specific day.
func (a *App) statOn(day, metric string, n int64) { a.buf.Inc("stats/d/"+day+"/"+metric, n) }

// act increments a per-user per-day activity counter. field: pl, dl, e, p, n, o
func (a *App) act(userID, field string, n int64) {
	a.buf.Inc("act/"+today()+"/"+userID+"/"+field, n)
}
