package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/meadow-platform/meadow/internal/ratelimit"
)

// Limiter applies keyed rate limits on a shared backend (Redis when configured;
// in-memory for single-instance development). Auth endpoints fall back to the
// in-memory backend when the shared backend is unreachable.
type Limiter struct {
	Backend  ratelimit.Backend
	Fallback ratelimit.Backend
	Disabled bool
	Log      *slog.Logger
}

// NewLimiter returns an in-memory limiter; the server swaps in Redis when configured.
func NewLimiter() *Limiter {
	m := ratelimit.NewMemory()
	return &Limiter{Backend: m, Fallback: m, Log: slog.Default()}
}

// Kind names the primary backend (memory | redis | postgres).
func (l *Limiter) Kind() string { return l.Backend.Kind() }

// Allow consumes one event for key with n events per period. If the shared
// backend is unreachable the request is allowed and the error is logged.
func (l *Limiter) Allow(ctx context.Context, key string, n int, per time.Duration) bool {
	return l.allow(ctx, key, n, per, true)
}

// AllowStrict is used for sign-in: when the shared backend is down, enforce
// limits on the in-memory fallback instead of failing open.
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
		l.Log.Warn("rate limit backend unavailable", "backend", l.Backend.Kind(), "fail_open", failOpen, "err", err)
		if failOpen {
			return true
		}
		ok, err = l.Fallback.Allow(ctx, key, n, per)
		if err != nil {
			l.Log.Error("rate limit fallback unavailable", "err", err)
			return false
		}
	}
	return ok
}
