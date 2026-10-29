package snowflake

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccessTokenCacheRefreshSurvivesCallerCancel(t *testing.T) {
	cache := &AccessTokenCache{}
	key := "u|c"
	var done atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	errCh := make(chan error, 1)
	go func() {
		_, err := cache.Token(ctx, key, func(rctx context.Context) (string, time.Time, error) {
			select {
			case <-time.After(50 * time.Millisecond):
				done.Store(true)
				return "access", time.Now().Add(time.Hour), nil
			case <-rctx.Done():
				return "", time.Time{}, rctx.Err()
			}
		})
		errCh <- err
	}()
	if err := <-errCh; err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if !done.Load() {
		t.Fatal("refresh did not complete")
	}
}

func TestAccessTokenCacheConcurrentRefreshSingleflight(t *testing.T) {
	cache := &AccessTokenCache{}
	key := "u2|c2"
	ctx := context.Background()
	var calls int32
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := cache.Token(ctx, key, func(context.Context) (string, time.Time, error) {
				atomic.AddInt32(&calls, 1)
				return "a", time.Now().Add(time.Hour), nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}
