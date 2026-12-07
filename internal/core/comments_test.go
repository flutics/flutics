package core

import (
	"context"
	"strings"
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

func TestCommentEditDeleteAuthorOnly(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, commentApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	var row string
	must(t, f.s.DB.QueryRow(ctx, `insert into "`+rt.Schema+`".notes (owner_id, shared) values ($1, true) returning id`, f.alice.ID).Scan(&row))
	c, err := f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", row, "hi @bob@t.test")
	must(t, err)

	if _, err := f.s.EditComment(ctx, pr.App.ID, f.bob.ID, "notes", row, c.ID, "mine now"); statusOf(err) != 404 {
		t.Fatalf("non-author edit = %v, want 404", err)
	}
	if err := f.s.DeleteComment(ctx, pr.App.ID, f.bob.ID, "notes", row, c.ID); statusOf(err) != 404 {
		t.Fatalf("non-author delete = %v, want 404", err)
	}
	e, err := f.s.EditComment(ctx, pr.App.ID, f.alice.ID, "notes", row, c.ID, "edited")
	must(t, err)
	if e.Body != "edited" || e.EditedAt == nil {
		t.Fatalf("edit = %+v", e)
	}
	must(t, f.s.DeleteComment(ctx, pr.App.ID, f.alice.ID, "notes", row, c.ID))
	if cs, _ := f.s.ListComments(ctx, pr.App.ID, f.bob.ID, "notes", row); len(cs) != 0 {
		t.Fatalf("deleted comment listed: %+v", cs)
	}
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 0 {
		t.Fatalf("deleted comment still notifies: %d", unread)
	}
	if _, err := f.s.EditComment(ctx, pr.App.ID, f.alice.ID, "notes", row, c.ID, "again"); statusOf(err) != 404 {
		t.Fatalf("edit after delete = %v, want 404", err)
	}
	var n, kept int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action in ('comment.edit','comment.delete') and target_id = $1`, c.ID).Scan(&n))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.record_comments where id=$1`, c.ID).Scan(&kept))
	if n != 2 || kept != 1 {
		t.Fatalf("audit rows=%d kept=%d, want 2 and 1", n, kept)
	}
}

func TestMentionNotifyPrefs(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, commentApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	var row string
	must(t, f.s.DB.QueryRow(ctx, `insert into "`+rt.Schema+`".notes (owner_id, shared) values ($1, true) returning id`, f.alice.ID).Scan(&row))
	count := func() (n int) {
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.email_outbox where workspace_id=$1 and action_id='comment.mention'`, f.wsA.ID).Scan(&n))
		return
	}
	if err := f.s.PutNotifyMentions(ctx, f.bob.ID, "sms"); statusOf(err) != 400 {
		t.Fatalf("bad mode = %v, want 400", err)
	}

	// email mode but no sender configured: inbox only.
	must(t, f.s.PutNotifyMentions(ctx, f.bob.ID, "email"))
	_, err = f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", row, "hi @bob@t.test")
	must(t, err)
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 1 || count() != 0 {
		t.Fatalf("unconfigured: unread=%d mails=%d", unread, count())
	}

	// With a sender, email mode queues one mail; a secret marker is defused.
	_, err = f.s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config) values ('email', '{"from_address":"noreply@t.test"}')
		on conflict (key) do update set config = excluded.config`)
	must(t, err)
	_, err = f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", row, "@bob@t.test {{secret:token}}")
	must(t, err)
	var to []string
	var text string
	must(t, f.s.DB.QueryRow(ctx, `select to_addrs, text_body from flutics.email_outbox where workspace_id=$1 and action_id='comment.mention'`, f.wsA.ID).Scan(&to, &text))
	if len(to) != 1 || to[0] != "bob@t.test" || strings.Contains(text, "{{") {
		t.Fatalf("mail to=%v text=%q", to, text)
	}

	// in_app sends no mail; off sends nothing at all.
	must(t, f.s.PutNotifyMentions(ctx, f.bob.ID, "in_app"))
	_, err = f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", row, "again @bob@t.test")
	must(t, err)
	if count() != 1 {
		t.Fatalf("in_app queued mail: %d", count())
	}
	must(t, f.s.PutNotifyMentions(ctx, f.bob.ID, "off"))
	_, err = f.s.AddComment(ctx, pr.App.ID, f.alice.ID, "notes", row, "last @bob@t.test")
	must(t, err)
	if _, unread, _ := f.s.ListNotifications(ctx, f.bob.ID); unread != 3 || count() != 1 {
		t.Fatalf("off: unread=%d mails=%d, want 3 and 1", unread, count())
	}
}
