package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Consumer handles every event; errors cause redelivery.
type Consumer struct {
	Name   string
	Handle func(ctx context.Context, ev Event, attempt int) error
}

// Bus publishes to a Queue and fans deliveries out to consumers.
type Bus struct {
	q           Queue
	consumers   []Consumer
	cancel      context.CancelFunc
	done        chan struct{}
	mu          sync.Mutex
	Concurrency int
	Log         *slog.Logger
}

// NewBus wraps a queue.
func NewBus(q Queue) *Bus {
	return &Bus{q: q, Concurrency: 2, Log: slog.Default()}
}

// Register adds a consumer; call before Start.
func (b *Bus) Register(name string, h func(ctx context.Context, ev Event, attempt int) error) {
	b.consumers = append(b.consumers, Consumer{Name: name, Handle: h})
}

// Queue returns the transport.
func (b *Bus) Queue() Queue { return b.q }

func prepare(ev Event) (Event, error) {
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
	return ev, nil
}

// PublishTx records the event inside tx when the queue supports it (the
// outbox), so it exists only if tx commits. Otherwise it returns a function
// that publishes the event; call it after the commit.
func (b *Bus) PublishTx(ctx context.Context, tx pgx.Tx, ev Event) (after func(), err error) {
	ev, err = prepare(ev)
	if err != nil {
		return func() {}, err
	}
	if tp, ok := b.q.(TxPublisher); ok && tx != nil {
		if err := tp.PublishTx(ctx, tx, ev); err != nil {
			return func() {}, err
		}
		return func() {}, nil
	}
	return func() { b.Publish(context.WithoutCancel(ctx), ev) }, nil
}

// Publish fills id/time defaults and hands the event to the queue.
func (b *Bus) Publish(ctx context.Context, ev Event) (Event, error) {
	ev, err := prepare(ev)
	if err != nil {
		return ev, err
	}
	err = b.q.Publish(ctx, ev)
	if err != nil {
		b.Log.Error("event publish failed", "type", ev.Type, "event", ev.ID, "err", err)
	}
	return ev, err
}

// Start begins consuming.
func (b *Bus) Start(parent context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	b.cancel = cancel
	b.done = make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < max(b.Concurrency, 1); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := b.q.Consume(ctx, b.dispatch); err != nil && ctx.Err() == nil {
					b.Log.Error("event consumer stopped; restarting", "err", err)
					time.Sleep(time.Second)
				}
			}
		}()
	}
	go func(done chan struct{}) { wg.Wait(); close(done) }(b.done)
}

// Stop drains what the in-process queue holds (up to 5s), then stops consuming.
func (b *Bus) Stop() {
	b.q.Close()
	if ip, ok := b.q.(*InProcess); ok {
		deadline := time.Now().Add(5 * time.Second)
		for ip.Pending() > 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
	}
	b.mu.Lock()
	cancel, done := b.cancel, b.done
	b.cancel = nil
	b.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (b *Bus) dispatch(ctx context.Context, d Delivery) error {
	var errs []error
	for _, c := range b.consumers {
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
