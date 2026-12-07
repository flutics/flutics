package core

import (
	"context"
	"testing"
)

const commentApp = `manifest: 1
name: Notes
slug: notes
version: 1.0.0
toolchain: "2026.10"
tables:
  notes:
    columns:
      owner_id: { type: user, default: $user_id }
      shared: { type: boolean, default: false }
    rls:
      select: "owner_id = current_user_id() or shared"
      insert: "true"
`

func TestCommentsMentionsAndInbox(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, commentApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	var open, hidden string
	ins := `insert into "` + rt.Schema + `".notes (owner_id, shared) values ($1, $2) returning id`
	must(t, f.s.DB.QueryRow(ctx, ins, f.alice.ID, true).Scan(&open))
	must(t, f.s.DB.QueryRow(ctx, ins, f.alice.ID, false).Scan(&hidden))

	// A visible row: the mentioned member is notified, the author is not.
	if _, err := f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", open, "ping @bob@t.test and @alice@t.test"); err != nil {
		t.Fatal(err)
	}
	ns, unread, err := f.s.ListNotifications(ctx, f.bob.ID)
	must(t, err)
	if len(ns) != 1 || unread != 1 || ns[0].ActorName != "alice" {
		t.Fatalf("bob inbox = %+v unread=%d", ns, unread)
	}
	if ns, _, _ := f.s.ListNotifications(ctx, f.alice.ID); len(ns) != 0 {
		t.Fatalf("author notified of own comment: %+v", ns)
	}
	cs, err := f.s.ListComments(ctx, pr.App.ID, f.bob.ID, "notes", open)
	must(t, err)
	if len(cs) != 1 {
		t.Fatalf("comments = %d", len(cs))
	}

	// A row the mentioned user cannot see: no notification, no read, no write.
	if _, err := f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", hidden, "secret for @bob@t.test"); err != nil {
		t.Fatal(err)
	}
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 1 {
		t.Fatalf("hidden-row mention leaked: unread=%d", unread)
	}
	if _, err := f.s.ListComments(ctx, pr.App.ID, f.bob.ID, "notes", hidden); statusOf(err) != 404 {
		t.Fatalf("hidden row list = %v, want 404", err)
	}
	if _, err := f.s.AddComment(ctx, pr.App.ID, f.bob.ID, "notes", hidden, "hi"); statusOf(err) != 404 {
		t.Fatalf("hidden row add = %v, want 404", err)
	}
	if _, err := f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "nope", open, "x"); statusOf(err) != 404 {
		t.Fatalf("unknown table = %v, want 404", err)
	}

	// Read state is per user.
	must(t, f.s.MarkNotificationsRead(ctx, f.alice.ID, nil))
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 1 {
		t.Fatal("another user's mark-read changed bob's inbox")
	}
	must(t, f.s.MarkNotificationsRead(ctx, f.bob.ID, nil))
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 0 {
		t.Fatalf("unread after mark-read = %d", unread)
	}
}

func statusOf(err error) int {
	if e, ok := AsError(err); ok {
		return e.Status
	}
	return 0
}

func TestNotificationsHiddenAfterMemberRemoved(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, commentApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	var id string
	must(t, f.s.DB.QueryRow(ctx, `insert into "`+rt.Schema+`".notes (owner_id, shared) values ($1, true) returning id`, f.alice.ID).Scan(&id))
	_, err = f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", id, "hi @bob@t.test")
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `delete from flutics.workspace_members where workspace_id=$1 and user_id=$2`, f.wsA.ID, f.bob.ID)
	must(t, err)
	if ns, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); len(ns) != 0 || unread != 0 {
		t.Fatalf("removed member still sees notifications: %+v unread=%d", ns, unread)
	}
}
