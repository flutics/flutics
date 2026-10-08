package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/flutics/meadow/internal/ratelimit"
)

// Limiter applies keyed rate limits on a shared backend (Postgres or Redis;
// in-memory only for single-instance development).
type Limiter struct {
	Backend  ratelimit.Backend
	Disabled bool
	Log      *slog.Logger
}

// NewLimiter returns an in-memory limiter; the server swaps in a shared backend.
func NewLimiter() *Limiter { return &Limiter{Backend: ratelimit.NewMemory(), Log: slog.Default()} }

// Kind names the backend (memory | postgres | redis).
func (l *Limiter) Kind() string { return l.Backend.Kind() }

// Allow consumes one event for key with n events per period. If the backend
// is unreachable the request is allowed and the error logged (app limits).
func (l *Limiter) Allow(ctx context.Context, key string, n int, per time.Duration) bool {
	return l.allow(ctx, key, n, per, true)
}

// AllowStrict is Allow that refuses when the backend is unreachable (sign-in).
func (l *Limiter) AllowStrict(ctx context.Context, key string, n int, per time.Duration) bool {
	return l.allow(ctx, key, n, per, false)
}

func (l *Limiter) allow(ctx context.Context, key string, n int, per time.Duration, failOpen bool) bool {
	if l.Disabled || n <= 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	ok, err := l.Backend.Allow(ctx, key, n, per)
	if err != nil {
		l.Log.Error("rate limit backend unavailable", "backend", l.Backend.Kind(), "fail_open", failOpen, "err", err)
		return failOpen
	}
	return ok
}
