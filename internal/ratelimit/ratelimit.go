// Package ratelimit provides keyed rate limiters shared across server
// instances. Postgres and Redis use GCRA (generic cell rate algorithm: one
// timestamp per key, burst = the limit), so every instance sees the same
// budget. The in-memory backend is for single-instance development.
package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Backend decides whether one more event for key fits in n events per period.
type Backend interface {
	Allow(ctx context.Context, key string, n int, per time.Duration) (bool, error)
	Kind() string // memory | postgres | redis
}

// Cleaner is implemented by backends that need periodic garbage collection.
type Cleaner interface {
	Cleanup(ctx context.Context) (int64, error)
}

// Pinger is implemented by backends with an external dependency (readiness).
type Pinger interface {
	Ping(ctx context.Context) error
}

// SpecKey appends the rate to the key, so a changed limit starts a fresh
// bucket instead of inheriting the old rate.
func SpecKey(key string, n int, per time.Duration) string {
	return fmt.Sprintf("%s|%d/%s", key, n, per)
}

// Memory is an in-process token-bucket limiter (single instance only).
type Memory struct {
	mu      sync.Mutex
	buckets map[string]*entry
	last    time.Time
}

type entry struct {
	l    *rate.Limiter
	seen time.Time
}

// NewMemory returns an empty in-memory limiter.
func NewMemory() *Memory { return &Memory{buckets: map[string]*entry{}, last: time.Now()} }

func (m *Memory) Kind() string { return "memory" }

func (m *Memory) Allow(_ context.Context, key string, n int, per time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if now.Sub(m.last) > time.Minute {
		for k, e := range m.buckets {
			if now.Sub(e.seen) > 10*time.Minute {
				delete(m.buckets, k)
			}
		}
		m.last = now
	}
	key = SpecKey(key, n, per)
	e := m.buckets[key]
	if e == nil {
		e = &entry{l: rate.NewLimiter(rate.Limit(float64(n)/per.Seconds()), n)}
		m.buckets[key] = e
	}
	e.seen = now
	return e.l.Allow(), nil
}

// gcra returns the emission interval and the burst tolerance in microseconds.
func gcra(n int, per time.Duration) (int64, int64) {
	return max(per.Microseconds()/int64(n), 1), per.Microseconds()
}
