package events_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/testdb"
)

var ctx = context.Background()

func openOutbox(t *testing.T) *pgxpool.Pool {
	pool, _, _ := testdb.Open(t, "outbox")
	pool.Exec(ctx, `truncate meadow.event_outbox`)
	return pool
}

func waitDrained(t *testing.T, o *events.Outbox) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if n, _ := o.Pending(ctx); n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("outbox not drained")
}

// Two instances dispatch the same outbox: every event is handled exactly once.
func TestOutboxExactlyOnceAcrossInstances(t *testing.T) {
	pool := openOutbox(t)
	var mu sync.Mutex
	seen := map[string]int{}
	byInstance := map[string]int{}
	buses := []*events.Bus{}
	var first *events.Outbox
	for _, id := range []string{"i-a", "i-b"} {
		o := events.NewOutbox(pool, id)
		o.Batch, o.Poll = 10, 10*time.Millisecond
		if first == nil {
			first = o
		}
		b := events.NewBus(o)
		b.Concurrency = 2
		inst := id
		b.Register("count", func(_ context.Context, ev events.Event, _ int) error {
			mu.Lock()
			seen[ev.ID]++
			byInstance[inst]++
			mu.Unlock()
			time.Sleep(time.Millisecond)
			return nil
		})
		buses = append(buses, b)
	}
	const n = 300
	for i := 0; i < n; i++ {
		if _, err := buses[i%2].Publish(ctx, events.Event{WorkspaceID: "w", Type: fmt.Sprintf("t.%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range buses {
		b.Start(ctx)
	}
	waitDrained(t, first)
	for _, b := range buses {
		b.Stop()
	}
	if len(seen) != n {
		t.Fatalf("handled %d distinct events, want %d", len(seen), n)
	}
	for id, c := range seen {
		if c != 1 {
			t.Fatalf("event %s handled %d times", id, c)
		}
	}
	if byInstance["i-a"] == 0 || byInstance["i-b"] == 0 {
		t.Fatalf("work not shared: %v", byInstance)
	}
	var multi int
	pool.QueryRow(ctx, `select count(*) from meadow.event_outbox where attempts <> 1 or processed_at is null`).Scan(&multi)
	if multi != 0 {
		t.Fatalf("%d rows not processed exactly once", multi)
	}
}

// A rolled-back transaction writes no event; a committed one is delivered,
// even when no dispatcher was running at commit time (crash/restart).
func TestOutboxTransactionalAndDurable(t *testing.T) {
	pool := openOutbox(t)
	o := events.NewOutbox(pool, "i-a")
	b := events.NewBus(o)
	tx, _ := pool.Begin(ctx)
	after, err := b.PublishTx(ctx, tx, events.Event{WorkspaceID: "w", Type: "rolled.back"})
	if err != nil {
		t.Fatal(err)
	}
	after()
	tx.Rollback(ctx)
	tx, _ = pool.Begin(ctx)
	b.PublishTx(ctx, tx, events.Event{WorkspaceID: "w", Type: "committed"})
	tx.Commit(ctx)
	var types []string
	rows, _ := pool.Query(ctx, `select event->>'type' from meadow.event_outbox`)
	for rows.Next() {
		var s string
		rows.Scan(&s)
		types = append(types, s)
	}
	rows.Close()
	if len(types) != 1 || types[0] != "committed" {
		t.Fatalf("outbox rows %v", types)
	}
	// "Restart": a new dispatcher picks it up.
	o2 := events.NewOutbox(pool, "i-b")
	got := ""
	n, err := o2.DispatchOnce(ctx, func(_ context.Context, d events.Delivery) error { got = d.Event.Type; return nil })
	if err != nil || n != 1 || got != "committed" {
		t.Fatalf("dispatch %d %q %v", n, got, err)
	}
}

func TestOutboxRetriesFailures(t *testing.T) {
	pool := openOutbox(t)
	o := events.NewOutbox(pool, "i-a")
	o.Publish(ctx, events.Event{ID: events.NewID(), WorkspaceID: "w", Type: "flaky"})
	calls := 0
	h := func(_ context.Context, d events.Delivery) error {
		calls++
		if d.Attempt == 1 {
			return fmt.Errorf("transient")
		}
		return nil
	}
	o.DispatchOnce(ctx, h)
	pool.Exec(ctx, `update meadow.event_outbox set available_at = now()`)
	o.DispatchOnce(ctx, h)
	var attempts int
	var done bool
	pool.QueryRow(ctx, `select attempts, processed_at is not null from meadow.event_outbox`).Scan(&attempts, &done)
	if calls != 2 || attempts != 2 || !done {
		t.Fatalf("calls %d attempts %d done %v", calls, attempts, done)
	}
}
