package core

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/events"
)

// With the Postgres outbox, publish and action events are written in the same
// transaction as the change: a rejected (rolled back) action leaves no event.
func TestEventsUseTransactionalOutbox(t *testing.T) {
	f := setup(t)
	f.s.DB.Exec(ctx, `truncate meadow.event_outbox`)
	ob := events.NewOutbox(f.s.DB, "i-test")
	f.s.InitEvents(ob)
	count := func(typ string) int {
		var n int
		f.s.DB.QueryRow(ctx, `select count(*) from meadow.event_outbox where event->>'type' = $1`, typ).Scan(&n)
		return n
	}
	_, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	if count("app.published") != 1 {
		t.Fatal("app.published not in outbox")
	}
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("notes"))
	must(t, err)
	// RLS refuses inserting a note owned by someone else: the transaction rolls back.
	if _, err := f.s.RunAction(ctx, app.ID, "create_note", map[string]any{"body": "x", "owner_id": f.bob.ID}, f.ident(t, f.alice, f.wsA), nil); err == nil {
		t.Fatal("RLS should refuse")
	}
	if count("action.executed") != 0 {
		t.Fatal("rolled-back action wrote an event")
	}
	_, err = f.s.RunAction(ctx, app.ID, "create_note", map[string]any{"body": "hello"}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	if count("action.executed") != 1 {
		t.Fatal("action.executed not in outbox")
	}
	// Dispatch: the persister writes meadow.events.
	for {
		n, err := ob.DispatchOnce(ctx, func(c2 context.Context, d events.Delivery) error { return f.s.persistEvent(c2, d.Event, d.Attempt) })
		must(t, err)
		if n == 0 {
			break
		}
	}
	evs, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{})
	must(t, err)
	if len(evs) != 2 {
		t.Fatalf("persisted %d events", len(evs))
	}
}
