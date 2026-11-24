// Package cluster coordinates Flutics server instances that share one Postgres
// database: instance heartbeats, cluster-wide scheduled jobs (each run claimed
// by exactly one instance) and LISTEN/NOTIFY fan-out for changes that every
// instance must apply (storage settings, new outbox events).
package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Node is this server process.
type Node struct {
	DB      *pgxpool.Pool
	ID      string
	Version string
	Log     *slog.Logger
}

// NewID returns a random instance id ("i-" + 12 hex). It is not derived from
// the hostname or address.
func NewID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return "i-" + hex.EncodeToString(b)
}

// New creates a node; id may be empty.
func New(db *pgxpool.Pool, id, version string, log *slog.Logger) *Node {
	if id == "" {
		id = NewID()
	}
	if log == nil {
		log = slog.Default()
	}
	return &Node{DB: db, ID: id, Version: version, Log: log}
}

// HeartbeatEvery is how often an instance refreshes flutics.instances.
const HeartbeatEvery = 15 * time.Second

// Beat records this instance as alive.
func (n *Node) Beat(ctx context.Context) error {
	_, err := n.DB.Exec(ctx, `insert into flutics.instances(id, version) values ($1, $2)
		on conflict (id) do update set last_seen = now(), version = excluded.version`, n.ID, n.Version)
	return err
}

// RunHeartbeat beats until ctx ends, then removes this instance's row.
func (n *Node) RunHeartbeat(ctx context.Context) {
	if err := n.Beat(ctx); err != nil {
		n.Log.Warn("instance heartbeat failed", "err", err)
	}
	t := time.NewTicker(HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			dctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			n.DB.Exec(dctx, `delete from flutics.instances where id = $1`, n.ID)
			cancel()
			return
		case <-t.C:
			if err := n.Beat(ctx); err != nil && ctx.Err() == nil {
				n.Log.Warn("instance heartbeat failed", "err", err)
			}
		}
	}
}

// Active counts instances seen within the window (2 minutes if zero).
func Active(ctx context.Context, db *pgxpool.Pool, within time.Duration) (int, error) {
	if within <= 0 {
		within = 2 * time.Minute
	}
	var n int
	err := db.QueryRow(ctx, `select count(*) from flutics.instances where last_seen > now() - make_interval(secs => $1)`, within.Seconds()).Scan(&n)
	return n, err
}

// Instance is one row of flutics.instances.
type Instance struct {
	ID        string    `json:"id"`
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
	LastSeen  time.Time `json:"last_seen"`
}

// List returns instances seen in the last 2 minutes.
func List(ctx context.Context, db *pgxpool.Pool) ([]Instance, error) {
	rows, err := db.Query(ctx, `select id, version, started_at, last_seen from flutics.instances where last_seen > now() - interval '2 minutes' order by started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Instance{}
	for rows.Next() {
		var i Instance
		if err := rows.Scan(&i.ID, &i.Version, &i.StartedAt, &i.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}
