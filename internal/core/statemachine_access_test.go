package core

import (
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
)

// MDW-122: runTransition reads the row `for update` and updates it in place, so it is a
// write path and must honour the table's allow_external flag. This exercises the wiring
// in runTransition itself rather than only the CheckTableAccess helper.
func TestRunTransitionHonoursTableFlags(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	pr, err := f.publish(t, f.wsA, f.builder, moveIssueApp)
	must(t, err)
	who := f.ident(t, f.alice, f.wsA)

	create, err := f.s.RunAction(ctx, pr.App.ID, "create", map[string]any{"title": "backlog item"}, who, nil)
	must(t, err)
	rowID := create.Rows[0]["id"].(string)

	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	mu := &manifest.Mutation{Kind: "transition", Machine: "issue", Row: "id", Event: "to_todo"}

	transition := func(id *Identity) error {
		t.Helper()
		tx, err := f.s.beginSession(ctx, rt, id, false, 5*time.Second)
		must(t, err)
		defer tx.Rollback(ctx)
		_, err = f.s.runTransition(ctx, tx, rt, mu, map[string]string{"id": rowID}, id)
		return err
	}

	// `issues` in moveIssueApp declares no allow_external, so an external caller is denied
	// before the row is touched. Assert the message, not just the status: `issues` RLS is
	// "true", so a widened RLS or a different 403 would otherwise mask a missing gate.
	if err := transition(&Identity{Kind: "external"}); status(err) != 403 || err.Error() != `table "issues" does not allow external access` {
		t.Fatalf("external transition want 403 table flag denial, got %v", err)
	}
	// Anonymous is not satisfied by AllowExternal either.
	if err := transition(&Identity{Kind: "anonymous"}); status(err) != 403 || err.Error() != `table "issues" does not allow anonymous access` {
		t.Fatalf("anonymous transition want 403 table flag denial, got %v", err)
	}
	// Internal callers keep working.
	if err := transition(who); err != nil {
		t.Fatalf("internal transition want nil, got %v", err)
	}
}
