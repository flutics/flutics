package events

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestBusDeliversAndRedelivers(t *testing.T) {
	b := NewBus(NewInProcess())
	var mu sync.Mutex
	seen := map[string]int{}
	failed := map[string]bool{}
	b.Register("persister", func(_ context.Context, ev Event, attempt int) error {
		mu.Lock()
		defer mu.Unlock()
		if ev.Type == "x.flaky" && !failed[ev.ID] {
			failed[ev.ID] = true
			return errors.New("transient")
		}
		seen[ev.Type]++
		return nil
	})
	b.Register("panics", func(_ context.Context, ev Event, _ int) error {
		if ev.Type == "x.panic" {
			panic("boom")
		}
		return nil
	})
	ctx := context.Background()
	b.Start(ctx)
	for _, typ := range []string{"a.one", "x.flaky", "b.two"} {
		ev, err := b.Publish(ctx, Event{WorkspaceID: "w", Type: typ})
		if err != nil || ev.ID == "" || ev.CreatedAt.IsZero() || string(ev.Payload) != "{}" {
			t.Fatalf("publish %s: %v %+v", typ, err, ev)
		}
	}
	b.Stop() // drains, including the scheduled redelivery
	mu.Lock()
	defer mu.Unlock()
	if seen["a.one"] != 1 || seen["b.two"] != 1 || seen["x.flaky"] != 1 {
		t.Fatalf("seen %v", seen)
	}
	if _, err := b.Publish(ctx, Event{Type: "no.workspace"}); err == nil {
		t.Fatal("missing workspace must fail")
	}
}

func TestInProcessDropsAfterMaxDeliveries(t *testing.T) {
	q := NewInProcess()
	q.Publish(context.Background(), Event{ID: "1", Type: "x"})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	attempts := 0
	go q.Consume(ctx, func(_ context.Context, d Delivery) error {
		mu.Lock()
		attempts = d.Attempt
		mu.Unlock()
		return errors.New("always")
	})
	time.Sleep(50 * time.Millisecond)
	for q.Pending() > 0 && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != MaxDeliveries {
		t.Fatalf("attempts = %d", attempts)
	}
}

func TestOutboxRetryScheduleSpansHours(t *testing.T) {
	var total time.Duration
	for a := 1; a < OutboxMaxDeliveries; a++ {
		d := outboxBackoff(a)
		if d <= 0 || (a > 1 && d < outboxBackoff(a-1)) {
			t.Fatalf("attempt %d: backoff %v must be positive and non-decreasing", a, d)
		}
		total += d
	}
	if total < 6*time.Hour || total > 12*time.Hour {
		t.Fatalf("outbox keeps retrying for %v, want 6h-12h", total)
	}
	if outboxBackoff(1000) != outboxBackoff(OutboxMaxDeliveries-1) || outboxBackoff(0) != outboxBackoff(1) {
		t.Fatal("out-of-range attempts must clamp")
	}
}
