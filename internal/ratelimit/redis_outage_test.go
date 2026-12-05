package ratelimit

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// outageURLs returns a Redis that refuses connections and one that accepts them
// and never answers, over plain TCP and TLS.
func outageURLs(t *testing.T) map[string]string {
	t.Helper()
	listen := func() net.Listener {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	down := listen()
	down.Close()
	hung := listen() // the kernel completes the handshake; nothing reads
	t.Cleanup(func() { hung.Close() })
	return map[string]string{
		"down":     "redis://" + down.Addr().String(),
		"hung":     "redis://" + hung.Addr().String(),
		"hung tls": "rediss://" + hung.Addr().String(),
	}
}

func TestRedisOutageIsBounded(t *testing.T) {
	for name, url := range outageURLs(t) {
		r, err := NewRedis(url)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		for call, f := range map[string]func(context.Context) error{
			"allow": func(ctx context.Context) error { _, err := r.Allow(ctx, "k", 1, time.Minute); return err },
			"ping":  r.Ping,
		} {
			start := time.Now()
			if err := f(context.Background()); err == nil {
				t.Errorf("%s %s: no error", name, call)
			}
			if d := time.Since(start); d > 600*time.Millisecond {
				t.Errorf("%s %s took %s", name, call, d)
			}
		}
	}
}

// A caller that waited for a pool slot must not get a fresh dial budget.
func TestRedisOutageBusyPoolTLS(t *testing.T) {
	r, err := NewRedis(outageURLs(t)["hung tls"] + "?pool_size=10")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var wg sync.WaitGroup
	ping := func(n int) {
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				start := time.Now()
				_ = r.Ping(context.Background())
				if d := time.Since(start); d > 300*time.Millisecond {
					t.Errorf("ping took %s", d)
				}
			}()
		}
	}
	ping(10) // take every slot
	time.Sleep(20 * time.Millisecond)
	ping(5) // wait for one
	wg.Wait()
}

func TestRedisURLErrorHidesPassword(t *testing.T) {
	_, err := NewRedis("redis://user:hunter2/x@localhost:6379")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("got %v", err)
	}
}
