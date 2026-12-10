package core

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
)

// An action.executed event written by a system/agent actor in a non-default
// org must persist from the outbox consumer's background context. FORCE RLS on
// flutics.events only allows the row when flutics.org_id matches the event's
// org, so the persister has to apply the event's own org instead of relying on
// the connection's default (or an unset cell-mode) GUC.
func TestPersistActionEventUsesEventOrg(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "event_rls")
	s := New(pool, st, cfg)
	ctx := context.Background()

	orgB, err := org.ParseID("00000000-0000-0000-0000-0000000000b2")
	must(t, err)
	tx, err := pool.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, orgB.String())
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'org-b','Org B','active')`, orgB.String())
	must(t, err)
	var wsB string
	err = tx.QueryRow(ctx, `insert into flutics.workspaces (org_id, slug, name) values ($1,'ws-b','WS B') returning id::text`, orgB.String()).Scan(&wsB)
	must(t, err)
	must(t, tx.Commit(ctx))

	ev := events.Event{
		ID:          events.NewID(),
		WorkspaceID: wsB,
		Type:        "action.executed",
		Payload:     json.RawMessage(`{"action":"sync","kind":"query","rows":1,"via":"agent"}`),
		Actor:       events.Actor{Kind: "system"},
		CreatedAt:   time.Now().UTC(),
	}

	// The policy stays strict: an event row whose org differs from the
	// connection's tenant is still rejected with 42501.
	tx, err = pool.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, org.DefaultID.String())
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.events(id, org_id, workspace_id, type) values ($1,$2,$3,'action.executed')`,
		events.NewID(), orgB.String(), wsB)
	tx.Rollback(ctx)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("cross-org event insert should fail with 42501, got %v", err)
	}

	// The persister runs outside a request (no org on ctx, like the outbox
	// dispatcher) and must persist the action event under its own org. Cover a
	// legacy row with no stamp, a stamped row, and a stale stamp from another
	// org that must fall back to the workspace owner.
	stamped := ev
	stamped.ID = events.NewID()
	stamped.OrgID = orgB.String()
	stale := ev
	stale.ID = events.NewID()
	stale.OrgID = org.DefaultID.String()
	for _, e := range []events.Event{ev, stamped, stale} {
		if err := s.persistEvent(ctx, e, 1); err != nil {
			t.Fatalf("persist action.executed %s (org %q): %v", e.ID, e.OrgID, err)
		}
	}
	var nB, nDefault int
	must(t, pool.QueryRow(org.WithContext(ctx, orgB), `select count(*) from flutics.events where workspace_id = $1`, wsB).Scan(&nB))
	must(t, pool.QueryRow(org.WithContext(ctx, org.DefaultID), `select count(*) from flutics.events where workspace_id = $1`, wsB).Scan(&nDefault))
	if nB != 3 || nDefault != 0 {
		t.Fatalf("persisted org B=%d default=%d, want 3 and 0", nB, nDefault)
	}
}

// Events published from a tenant request carry the request org so the
// background persister normally needs no workspace lookup.
func TestEmitStampsEventOrg(t *testing.T) {
	b := events.NewBus(events.NewInProcess())
	got := make(chan events.Event, 1)
	b.Register("capture", func(_ context.Context, ev events.Event, _ int) error {
		got <- ev
		return nil
	})
	b.Start(context.Background())
	defer b.Stop()
	s := &Service{Bus: b}
	s.emitAs(org.WithContext(context.Background(), org.DefaultID), "ws", "", "app", "test.stamped", events.Actor{Kind: "system"}, nil)
	select {
	case ev := <-got:
		if ev.OrgID != org.DefaultID.String() {
			t.Fatalf("org_id = %q, want %q", ev.OrgID, org.DefaultID.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event not delivered")
	}
}
