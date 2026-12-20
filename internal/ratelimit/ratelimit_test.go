package ratelimit

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/redis/go-redis/v9"
)

// exercise sends 3n requests from two "instances" (two backends sharing the
// store) and expects exactly n to pass: the budget is shared.
func exercise(t *testing.T, a, b Backend) {
	t.Helper()
	ctx := context.Background()
	key := fmt.Sprintf("test:%d", time.Now().UnixNano())
	const n = 20
	var ok atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 3*n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			be := a
			if i%2 == 1 {
				be = b
			}
			allowed, err := be.Allow(ctx, key, n, time.Hour)
			if err != nil {
				t.Error(err)
			}
			if allowed {
				ok.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != n {
		t.Fatalf("%s: %d allowed across two instances, want %d", a.Kind(), ok.Load(), n)
	}
	// A different rate on the same key is a different bucket (republished rate_limit).
	if allowed, _ := a.Allow(ctx, key, n+1, time.Hour); !allowed {
		t.Fatalf("%s: a changed rate must start a fresh bucket", a.Kind())
	}
}

func TestPostgresShared(t *testing.T) {
	pool, _, _ := testdb.Open(t, "ratelimit")
	exercise(t, NewPostgres(pool), NewPostgres(pool))
	// Refill: 2 per 200ms → after 250ms one more request fits.
	p := NewPostgres(pool)
	ctx := context.Background()
	key := fmt.Sprintf("refill:%d", time.Now().UnixNano())
	p.Allow(ctx, key, 2, 200*time.Millisecond)
	p.Allow(ctx, key, 2, 200*time.Millisecond)
	if ok, _ := p.Allow(ctx, key, 2, 200*time.Millisecond); ok {
		t.Fatal("third request within the window must be refused")
	}
	time.Sleep(250 * time.Millisecond)
	if ok, _ := p.Allow(ctx, key, 2, 200*time.Millisecond); !ok {
		t.Fatal("budget must refill")
	}
	if _, err := p.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestRedisShared(t *testing.T) {
	url := os.Getenv("FLUTICS_TEST_REDIS_URL")
	if url == "" {
		url = "redis://127.0.0.1:6379/15"
	}
	a, err := NewRedis(url)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Ping(context.Background()); err != nil {
		t.Skipf("redis not available (%v); set FLUTICS_TEST_REDIS_URL", err)
	}
	b, _ := NewRedis(url)
	defer a.Close()
	defer b.Close()
	exercise(t, a, b)
}

func TestMemory(t *testing.T) {
	m := NewMemory()
	exercise(t, m, m)
}

func TestRedisMiniredis(t *testing.T) {
	s, err := miniredis.Run()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Production NewRedis uses 200ms deadlines; this test runs 60 concurrent Allows and flakes under CPU load without a wider bound.
	mk := func() *Redis {
		return &Redis{
			C:       redis.NewClient(&redis.Options{Addr: s.Addr(), DB: 0}),
			Prefix:  "flutics:rl:",
			Timeout: 10 * time.Second,
		}
	}
	a := mk()
	defer a.Close()
	b := mk()
	defer b.Close()
	exercise(t, a, b)
}
