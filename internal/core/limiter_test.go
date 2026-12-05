package core

import (
	"context"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/ratelimit"
)

type brokenBackend struct{}

func (brokenBackend) Allow(context.Context, string, int, time.Duration) (bool, error) {
	return false, context.DeadlineExceeded
}
func (brokenBackend) Kind() string { return "broken" }

func TestLimiterAuthFallsBackToMemory(t *testing.T) {
	l := NewLimiter()
	l.Backend = brokenBackend{}
	ctx := context.Background()
	key := "auth:test"
	for range 5 {
		if !l.AllowStrict(ctx, key, 5, time.Minute) {
			t.Fatal("auth request within the limit should pass via memory fallback")
		}
	}
	if l.AllowStrict(ctx, key, 5, time.Minute) {
		t.Fatal("memory fallback must enforce the limit")
	}
	if !l.Allow(ctx, key, 5, time.Minute) {
		t.Fatal("fail-open should allow when backend is down")
	}
}

func TestLimiterSharedMemory(t *testing.T) {
	l := NewLimiter()
	l.Backend = ratelimit.NewMemory()
	ctx := context.Background()
	key := "k"
	if !l.Allow(ctx, key, 2, time.Hour) || !l.Allow(ctx, key, 2, time.Hour) {
		t.Fatal("first two should pass")
	}
	if l.Allow(ctx, key, 2, time.Hour) {
		t.Fatal("third within window should be refused")
	}
}
