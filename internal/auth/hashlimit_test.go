package auth

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setLimit(t *testing.T, slots int, wait time.Duration) {
	sem, w := hashSem, hashWait
	t.Cleanup(func() { hashSem, hashWait = sem, w })
	SetHashLimit(slots, wait)
}

func TestHashSlots(t *testing.T) {
	for capMiB, want := range map[uint64]int{0: 4, 400: 2, 1024: 2, 1536: 3, 2048: 4, 65536: 4} {
		if got := HashSlots(capMiB << 20); got != want {
			t.Errorf("%d MiB: got %d, want %d", capMiB, got, want)
		}
	}
}

// Many callers at once never exceed the limit, and all that wait long enough finish.
func TestHashLimitHolds(t *testing.T) {
	setLimit(t, 3, time.Minute)
	var running, peak, done atomic.Int32
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			err := withHashSlot(context.Background(), func() {
				n := running.Add(1)
				for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
				}
				time.Sleep(5 * time.Millisecond)
				running.Add(-1)
			})
			if err == nil {
				done.Add(1)
			}
		})
	}
	wg.Wait()
	if peak.Load() != 3 || done.Load() != 40 {
		t.Fatalf("peak %d (want 3), done %d (want 40)", peak.Load(), done.Load())
	}
}

// Every password function goes through the limit.
func TestPasswordFunctionsReportBusy(t *testing.T) {
	setLimit(t, 0, 10*time.Millisecond)
	ctx := context.Background()
	if _, err := HashPassword(ctx, "correct horse"); !errors.Is(err, ErrBusy) {
		t.Errorf("HashPassword: %v", err)
	}
	if ok, err := VerifyPassword(ctx, dummyHash, "not-a-real-password"); ok || !errors.Is(err, ErrBusy) {
		t.Errorf("VerifyPassword: %v %v", ok, err)
	}
	if err := BurnTime(ctx, "whatever"); !errors.Is(err, ErrBusy) {
		t.Errorf("BurnTime: %v", err)
	}
}

func TestCanceledWaiterFreesItsPlace(t *testing.T) {
	setLimit(t, 1, time.Minute)
	started, release, held := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		held <- withHashSlot(context.Background(), func() { close(started); <-release })
	}()
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() {
		waiter <- withHashSlot(ctx, func() { t.Error("canceled caller ran") })
	}()
	cancel()
	if err := <-waiter; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter: %v", err)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if err := withHashSlot(context.Background(), func() {}); err != nil {
		t.Fatalf("slot not free: %v", err)
	}
}
