package core

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter is an in-memory keyed token-bucket limiter (Redis in production).
type Limiter struct {
	mu       sync.Mutex
	buckets  map[string]*entry
	last     time.Time
	Disabled bool
}

type entry struct {
	l    *rate.Limiter
	seen time.Time
}

func NewLimiter() *Limiter { return &Limiter{buckets: map[string]*entry{}, last: time.Now()} }

// Allow consumes one token for key with n events per period.
func (l *Limiter) Allow(key string, n int, per time.Duration) bool {
	if l.Disabled || n <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.last) > time.Minute {
		for k, e := range l.buckets {
			if now.Sub(e.seen) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.last = now
	}
	e := l.buckets[key]
	if e == nil {
		e = &entry{l: rate.NewLimiter(rate.Limit(float64(n)/per.Seconds()), n)}
		l.buckets[key] = e
	}
	e.seen = now
	return e.l.Allow()
}
