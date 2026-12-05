package cluster

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Notification channels.
const (
	ChanSettings   = "flutics_settings"     // payload: setting key
	ChanOutbox     = "flutics_outbox"       // new events to dispatch
	ChanEmail      = "flutics_email"        // new email outbox rows
	ChanDeliveries = "flutics_deliveries"   // new app event deliveries
	ChanApps       = "flutics_apps_changed" // payload: workspace id (agent tool lists)
	ChanRealtime   = "flutics_realtime"     // payload: topic (app id:channel:key), never data
)

// Notify sends a notification; inside a transaction it is delivered at commit.
func Notify(ctx context.Context, q Execer, channel, payload string) error {
	_, err := q.Exec(ctx, `select pg_notify($1, $2)`, channel, payload)
	return err
}

// Execer is satisfied by *pgxpool.Pool, *pgx.Conn and pgx.Tx.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Listen holds one dedicated connection with LISTEN on every channel in
// handlers and calls the handler for each notification. After a reconnect
// every handler is called with an empty payload, because notifications sent
// while disconnected are lost; handlers treat "" as "re-read everything".
func (n *Node) Listen(ctx context.Context, pool *pgxpool.Pool, handlers map[string]func(payload string)) {
	backoff := time.Second
	first := true
	for ctx.Err() == nil {
		err := n.listenOnce(ctx, pool, handlers, !first)
		first = false
		if ctx.Err() != nil {
			return
		}
		n.Log.Warn("notification listener disconnected; reconnecting", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (n *Node) listenOnce(ctx context.Context, pool *pgxpool.Pool, handlers map[string]func(string), resync bool) error {
	pc, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	conn := pc.Hijack() // a dedicated connection, outside the pool's accounting
	defer conn.Close(context.Background())
	for ch := range handlers {
		if _, err := conn.Exec(ctx, `listen `+ch); err != nil {
			return err
		}
	}
	if resync {
		for _, h := range handlers {
			h("")
		}
	}
	for {
		nt, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		if h := handlers[nt.Channel]; h != nil {
			h(nt.Payload)
		}
	}
}
