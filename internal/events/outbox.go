package events

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TxPublisher is a queue that can record an event inside the caller's
// transaction, so the event exists if and only if the change committed.
type TxPublisher interface {
	PublishTx(ctx context.Context, tx pgx.Tx, ev Event) error
}

// Outbox is the durable, multi-instance queue: events are rows in
// flutics.event_outbox, written in the same transaction as the change that
// caused them. Every instance runs dispatchers that claim pending rows with
// FOR UPDATE SKIP LOCKED, so each event is handled by one instance at a time
// and survives restarts. A NOTIFY on flutics_outbox wakes dispatchers; a slow
// poll covers missed notifications.
type Outbox struct {
	DB       *pgxpool.Pool
	Instance string        // recorded in processed_by
	Batch    int           // rows per claim (100)
	Poll     time.Duration // idle poll interval (2s)
	Log      *slog.Logger
	wake     chan struct{}
}

// NewOutbox returns an outbox on db for the given instance id.
func NewOutbox(db *pgxpool.Pool, instance string) *Outbox {
	return &Outbox{DB: db, Instance: instance, Batch: 100, Poll: 2 * time.Second, Log: slog.Default(), wake: make(chan struct{}, 1)}
}

func (o *Outbox) Kind() string { return "postgres-outbox" }

// Wake makes idle dispatchers look for work now (called on NOTIFY).
func (o *Outbox) Wake() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

const outboxInsert = `with i as (insert into flutics.event_outbox(event) values ($1) returning 1) select pg_notify('flutics_outbox', '') from i`

// Publish inserts the event on its own (autocommit).
func (o *Outbox) Publish(ctx context.Context, ev Event) error {
	b, _ := json.Marshal(ev)
	_, err := o.DB.Exec(ctx, outboxInsert, b)
	return err
}

// PublishTx inserts the event in tx; it is dispatched only after tx commits.
func (o *Outbox) PublishTx(ctx context.Context, tx pgx.Tx, ev Event) error {
	b, _ := json.Marshal(ev)
	_, err := tx.Exec(ctx, outboxInsert, b)
	return err
}

// Consume dispatches pending events until ctx is cancelled.
func (o *Outbox) Consume(ctx context.Context, h Handler) error {
	for {
		n, err := o.DispatchOnce(ctx, h)
		if err != nil && ctx.Err() == nil {
			o.Log.Warn("outbox dispatch failed", "err", err)
		}
		if n >= o.Batch && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-o.wake:
		case <-time.After(o.Poll):
		}
	}
}

// DispatchOnce claims up to Batch due events, handles them and records the
// outcome in one transaction. Rows locked by another instance are skipped.
// The batch finishes even if ctx is cancelled mid-way (bounded by 60s), so a
// shutdown does not leave half-recorded work.
func (o *Outbox) DispatchOnce(ctx context.Context, h Handler) (int, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	tx, err := o.DB.Begin(bctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(bctx)
	rows, err := tx.Query(bctx, `select seq, event, attempts from flutics.event_outbox
		where processed_at is null and available_at <= now() order by seq limit $1 for update skip locked`, o.Batch)
	if err != nil {
		return 0, err
	}
	type item struct {
		seq      int64
		ev       Event
		attempts int
	}
	items := []item{}
	for rows.Next() {
		var it item
		var raw []byte
		if err := rows.Scan(&it.seq, &raw, &it.attempts); err != nil {
			rows.Close()
			return 0, err
		}
		if err := json.Unmarshal(raw, &it.ev); err != nil {
			it.ev = Event{ID: "invalid"}
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, it := range items {
		attempt := it.attempts + 1
		herr := h(bctx, Delivery{Event: it.ev, Attempt: attempt})
		switch {
		case herr == nil:
			_, err = tx.Exec(bctx, `update flutics.event_outbox set processed_at = now(), processed_by = $2, attempts = $3, last_error = null where seq = $1`,
				it.seq, o.Instance, attempt)
		case attempt >= OutboxMaxDeliveries:
			o.Log.Error("event dead-lettered after max deliveries", "event", it.ev.ID, "type", it.ev.Type, "err", herr)
			_, err = tx.Exec(bctx, `update flutics.event_outbox set processed_at = now(), processed_by = $2, attempts = $3, last_error = $4, dead_letter = true where seq = $1`,
				it.seq, o.Instance, attempt, herr.Error())
		default:
			_, err = tx.Exec(bctx, `update flutics.event_outbox set attempts = $2, last_error = $3, available_at = now() + make_interval(secs => $4) where seq = $1`,
				it.seq, attempt, herr.Error(), outboxBackoff(attempt).Seconds())
		}
		if err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(bctx); err != nil {
		return 0, err
	}
	return len(items), nil
}

// Pending counts events not yet processed.
func (o *Outbox) Pending(ctx context.Context) (int, error) {
	var n int
	err := o.DB.QueryRow(ctx, `select count(*) from flutics.event_outbox where processed_at is null`).Scan(&n)
	return n, err
}

// Cleanup removes processed events older than keep (the persisted copy lives in flutics.events).
func (o *Outbox) Cleanup(ctx context.Context, keep time.Duration) (int64, error) {
	tag, err := o.DB.Exec(ctx, `delete from flutics.event_outbox where processed_at < now() - make_interval(secs => $1)`, keep.Seconds())
	return tag.RowsAffected(), err
}

// Close is a no-op: published events are already durable.
func (o *Outbox) Close() error { return nil }
