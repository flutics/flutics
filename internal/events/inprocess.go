package events

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// InProcess is a buffered in-memory queue. Events are lost on restart.
type InProcess struct {
	ch     chan Delivery
	mu     sync.Mutex
	closed bool
	// pending counts events published but not yet finished (buffered,
	// being handled, or waiting for a redelivery).
	pending atomic.Int64
	Log     *slog.Logger
}

// NewInProcess returns an empty in-process queue.
func NewInProcess() *InProcess {
	return &InProcess{ch: make(chan Delivery, 4096), Log: slog.Default()}
}

func (q *InProcess) Kind() string { return "inprocess" }

// Publish enqueues the event.
func (q *InProcess) Publish(ctx context.Context, ev Event) error {
	q.mu.Lock()
	closed := q.closed
	q.mu.Unlock()
	if closed {
		return errors.New("queue closed")
	}
	q.pending.Add(1)
	select {
	case q.ch <- Delivery{Event: ev, Attempt: 1}:
		return nil
	case <-ctx.Done():
		q.pending.Add(-1)
		return ctx.Err()
	}
}

// Consume handles deliveries; failed ones are re-enqueued with backoff up to MaxDeliveries.
func (q *InProcess) Consume(ctx context.Context, h Handler) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d := <-q.ch:
			q.handle(ctx, d, h)
		}
	}
}

func (q *InProcess) handle(ctx context.Context, d Delivery, h Handler) {
	err := h(ctx, d)
	if err == nil {
		q.pending.Add(-1)
		return
	}
	if d.Attempt >= MaxDeliveries {
		q.Log.Error("event dropped after max deliveries", "event", d.Event.ID, "type", d.Event.Type, "err", err)
		q.pending.Add(-1)
		return
	}
	next := Delivery{Event: d.Event, Attempt: d.Attempt + 1}
	time.AfterFunc(backoff(d.Attempt), func() { q.ch <- next })
}

// Close stops accepting events.
func (q *InProcess) Close() error {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	return nil
}

// Pending reports events not yet fully handled.
func (q *InProcess) Pending() int { return int(q.pending.Load()) }
