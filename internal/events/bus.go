package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Consumer is an in-process subscriber. Consumers must be idempotent per event id.
type Consumer struct {
	Name   string
	Handle func(ctx context.Context, ev Event, attempt int) error
}

// Bus publishes events to the active queue and runs the consumers.
type Bus struct {
	mu          sync.RWMutex
	q           Queue
	consumers   []Consumer
	cancel      context.CancelFunc
	done        chan struct{}
	Group       string
	Concurrency int
	Log         *slog.Logger
}

// NewBus returns a bus on the given queue (not yet consuming).
func NewBus(q Queue) *Bus {
	return &Bus{q: q, Group: "meadow", Concurrency: 4, Log: slog.Default()}
}

// Register adds a consumer. Call before Start.
func (b *Bus) Register(name string, fn func(ctx context.Context, ev Event, attempt int) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consumers = append(b.consumers, Consumer{Name: name, Handle: fn})
}

// Queue returns the active queue.
func (b *Bus) Queue() Queue {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.q
}

// Consumers lists registered consumer names.
func (b *Bus) Consumers() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := []string{}
	for _, c := range b.consumers {
		out = append(out, c.Name)
	}
	return out
}

// Publish fills id/time defaults and hands the event to the queue.
func (b *Bus) Publish(ctx context.Context, ev Event) (Event, error) {
	if ev.ID == "" {
		ev.ID = NewID()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	if len(ev.Payload) == 0 {
		ev.Payload = json.RawMessage(`{}`)
	}
	if ev.Type == "" || ev.WorkspaceID == "" {
		return ev, errors.New("event type and workspace are required")
	}
	err := b.Queue().Publish(ctx, ev)
	if err != nil {
		b.Log.Error("event publish failed", "type", ev.Type, "event", ev.ID, "queue", b.Queue().Kind(), "err", err)
	}
	return ev, err
}

// Start begins consuming from the current queue.
func (b *Bus) Start(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startLocked(ctx)
}

func (b *Bus) startLocked(parent context.Context) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	b.cancel = cancel
	done := make(chan struct{})
	b.done = done
	q := b.q
	n := max(b.Concurrency, 1)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				err := q.Consume(ctx, b.Group, b.dispatch)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					b.Log.Error("event consumer stopped; retrying", "queue", q.Kind(), "err", err)
				}
				sleep(ctx, 2*time.Second)
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
}

// Switch replaces the queue: new events go to q immediately, the old queue's
// consumers are stopped (in-process buffers are drained first) and closed.
func (b *Bus) Switch(ctx context.Context, q Queue) {
	b.mu.Lock()
	old, oldCancel, oldDone := b.q, b.cancel, b.done
	b.q = q
	running := oldCancel != nil
	if running {
		b.startLocked(ctx)
	}
	b.mu.Unlock()
	if old == nil || old == q {
		return
	}
	old.Close()
	if ip, ok := old.(*InProcess); ok {
		deadline := time.Now().Add(10 * time.Second)
		for ip.Pending() > 0 && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if running {
		oldCancel()
		<-oldDone
	}
}

// Stop cancels consumption and closes the queue.
func (b *Bus) Stop() {
	b.mu.Lock()
	cancel, done, q := b.cancel, b.done, b.q
	b.cancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	q.Close()
}

// dispatch runs every consumer; any error makes the queue redeliver the event
// (consumers that already succeeded skip it by id).
func (b *Bus) dispatch(ctx context.Context, d Delivery) error {
	b.mu.RLock()
	cs := append([]Consumer{}, b.consumers...)
	b.mu.RUnlock()
	var errs []error
	for _, c := range cs {
		if err := safeCall(ctx, c, d); err != nil {
			b.Log.Warn("event consumer failed", "consumer", c.Name, "event", d.Event.ID, "type", d.Event.Type, "attempt", d.Attempt, "err", err)
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
		}
	}
	return errors.Join(errs...)
}

func safeCall(ctx context.Context, c Consumer, d Delivery) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return c.Handle(ctx, d.Event, d.Attempt)
}
