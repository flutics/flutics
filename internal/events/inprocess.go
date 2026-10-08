package events

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// InProcess is a buffered in-memory queue for single-node deployments and
// development. Events are lost on restart; use Redis or SQS for durability.
type InProcess struct {
	mu     sync.Mutex
	groups map[string]chan Delivery
	closed bool
	retry  atomic.Int64 // redeliveries waiting for their backoff
	busy   atomic.Int64 // deliveries being handled right now
	Log    *slog.Logger
}

// NewInProcess returns an empty in-process queue.
func NewInProcess() *InProcess {
	return &InProcess{groups: map[string]chan Delivery{}, Log: slog.Default()}
}

func (q *InProcess) Kind() string { return KindInProcess }

func (q *InProcess) group(name string) chan Delivery {
	q.mu.Lock()
	defer q.mu.Unlock()
	ch := q.groups[name]
	if ch == nil {
		ch = make(chan Delivery, 4096)
		q.groups[name] = ch
	}
	return ch
}

// Publish enqueues the event for every consumer group seen so far.
func (q *InProcess) Publish(ctx context.Context, ev Event) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return errors.New("queue closed")
	}
	chans := make([]chan Delivery, 0, len(q.groups))
	for _, ch := range q.groups {
		chans = append(chans, ch)
	}
	q.mu.Unlock()
	if len(chans) == 0 {
		// No consumer yet: park the event for the default group.
		chans = append(chans, q.group("meadow"))
	}
	for _, ch := range chans {
		select {
		case ch <- Delivery{Event: ev, Attempt: 1}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Consume handles deliveries; failed ones are re-enqueued with backoff up to MaxDeliveries.
func (q *InProcess) Consume(ctx context.Context, group string, h Handler) error {
	ch := q.group(group)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d, ok := <-ch:
			if !ok {
				return nil
			}
			q.busy.Add(1)
			q.handle(ctx, ch, d, h)
			q.busy.Add(-1)
		}
	}
}

func (q *InProcess) handle(ctx context.Context, ch chan Delivery, d Delivery, h Handler) {
	err := h(ctx, d)
	if err == nil {
		return
	}
	if d.Attempt >= MaxDeliveries {
		q.Log.Error("event dropped after max deliveries", "event", d.Event.ID, "type", d.Event.Type, "err", err)
		return
	}
	next := Delivery{Event: d.Event, Attempt: d.Attempt + 1}
	q.retry.Add(1)
	time.AfterFunc(backoff(d.Attempt), func() {
		ch <- next
		q.retry.Add(-1)
	})
}

func (q *InProcess) Check(context.Context) error { return nil }

// Close stops accepting events; consumers drain what is buffered and return.
func (q *InProcess) Close() error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	q.closed = true
	q.mu.Unlock()
	return nil
}

// Pending reports buffered and scheduled deliveries (drain on switch, diagnostics).
func (q *InProcess) Pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := int(q.retry.Load() + q.busy.Load())
	for _, ch := range q.groups {
		n += len(ch)
	}
	return n
}
