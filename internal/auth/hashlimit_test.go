package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestSlotsFromMemoryCap(t *testing.T) {
	if got := SlotsFromMemoryCap(0); got != 4 {
		t.Fatalf("no cap: got %d", got)
	}
	if got := SlotsFromMemoryCap(400 << 20); got != 2 {
		t.Fatalf("400MiB: got %d", got)
	}
	if got := SlotsFromMemoryCap(1536 << 20); got != 3 {
		t.Fatalf("1.5GiB: got %d", got)
	}
	if got := SlotsFromMemoryCap(4 << 30); got != 4 {
		t.Fatalf("4GiB: got %d", got)
	}
}

func TestHashConcurrencyCap(t *testing.T) {
	origWait := hashWait
	t.Cleanup(func() {
		TestSetHashRunHook(nil)
		SetHashWait(origWait)
		SetHashConcurrency(2)
	})

	const slots = 2
	SetHashConcurrency(slots)
	SetHashWait(150 * time.Millisecond)

	entered := make(chan struct{}, slots)
	release := make(chan struct{})
	TestSetHashRunHook(func(run func()) {
		entered <- struct{}{}
		<-release
		run()
	})

	var wg sync.WaitGroup
	errs := make([]error, slots)
	for i := 0; i < slots; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = HashPassword(context.Background(), "hold-pass-"+string(rune('a'+i)))
		}(i)
	}
	for i := 0; i < slots; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("hash slots did not start")
		}
	}
	if n := hashRunningCount(); n != slots {
		t.Fatalf("running %d want %d", n, slots)
	}

	t0 := time.Now()
	_, err := HashPassword(context.Background(), "extra-password")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("extra hash waited %s", d)
	}

	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("holder %d: %v", i, err)
		}
	}
}

func TestHashWaiterCanceledFreesNoSlot(t *testing.T) {
	origWait := hashWait
	t.Cleanup(func() {
		TestSetHashRunHook(nil)
		SetHashWait(origWait)
		SetHashConcurrency(2)
	})

	SetHashConcurrency(1)
	SetHashWait(3 * time.Second)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	TestSetHashRunHook(func(run func()) {
		entered <- struct{}{}
		<-release
		run()
	})

	go func() {
		_, _ = HashPassword(context.Background(), "blocker-xx")
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("blocker did not start")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := HashPassword(ctx, "waiter-xx")
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not return")
	}
	if n := hashRunningCount(); n != 1 {
		t.Fatalf("running %d want 1 after cancel", n)
	}
	close(release)
	time.Sleep(50 * time.Millisecond)
}