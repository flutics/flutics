package core

import (
	"encoding/json"
	"strings"
	"testing"
)

const queueApp = `
manifest: 1
name: Jobs
slug: jobs
tables:
  jobs:
    columns:
      note: { type: text, required: true }
      qty: { type: bigint }
      author: { type: user, default: $user_id }
    rls:
      select: "true"
      insert: "author = current_user_id()"
  switches:
    columns: { name: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: add
    kind: insert_data
    table: jobs
    args: { note: {}, qty: { type: bigint, optional: true } }
    rate_limit: 1000/min
    queue: true
  - id: approve
    kind: transaction
    require: sales-ops
    args: { note: { type: text, required: true } }
    assertions:
      - id: ready
        sql: "select exists(select 1 from switches where name = 'ready')"
        error: { code: NOT_READY, message: "not ready" }
    mutations:
      - kind: insert
        table: jobs
        args: { note: ":note" }
    rate_limit: 1000/min
    queue: true
  - id: flip
    kind: insert_data
    table: switches
    args: { name: {} }
`

type jobs struct {
	*ledger
}

func setupJobs(t *testing.T) jobs {
	t.Helper()
	f := setup(t)
	r, err := f.publish(t, f.wsA, f.owner, queueApp)
	must(t, err)
	l := &ledger{fixture: f, app: r.App.ID}
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, l.app).Scan(&l.schema))
	return jobs{l}
}

func (j jobs) rows(t *testing.T) int {
	t.Helper()
	return j.count(t, `select count(*) from `+j.schema+`.jobs`)
}

func (j jobs) state(t *testing.T, note string) (s state) {
	t.Helper()
	must(t, j.s.DB.QueryRow(ctx, `select d.status, coalesce(d.last_error,''), d.attempts
		from flutics.event_deliveries d join flutics.app_events e on e.id = d.event_id
		where e.data->>'note' = $1`, note).Scan(&s.Status, &s.Error, &s.Attempts))
	return s
}

const queued = `select count(*) from flutics.app_events where type like 'queue:%'`

func TestQueueRunsAsSenderAndDedupes(t *testing.T) {
	j := setupJobs(t)
	args := map[string]any{"note": "a", "qty": json.Number("9007199254740993")}
	must(t, j.s.Enqueue(ctx, j.app, "add", args, j.alice.ID, "k"))
	must(t, j.s.Enqueue(ctx, j.app, "add", args, j.alice.ID, "k"))
	if n := j.rows(t); n != 0 {
		t.Fatalf("send ran the action: %d", n)
	}
	// Another user's equal key is their own.
	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "b"}, j.bob.ID, "k"))
	if n := j.count(t, queued); n != 2 {
		t.Fatalf("events %d", n)
	}
	if n := j.dispatch(t); n != 2 {
		t.Fatalf("delivered %d", n)
	}
	if n := j.count(t, `select count(*) from `+j.schema+`.jobs where note = 'a' and author = $1 and qty = 9007199254740993`, j.alice.ID); n != 1 {
		t.Fatalf("alice's row %d: %+v", n, j.state(t, "a"))
	}
	if n := j.count(t, `select count(*) from `+j.schema+`.jobs where note = 'b' and author = $1`, j.bob.ID); n != 1 {
		t.Fatalf("bob's row %d", n)
	}
	// Without a key every send is stored.
	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "c"}, j.alice.ID, ""))
	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "c"}, j.alice.ID, ""))
	if n := j.dispatch(t); n != 2 {
		t.Fatalf("unkeyed delivered %d", n)
	}
	// A replay would repeat the user's write.
	var event string
	must(t, j.s.DB.QueryRow(ctx, `select id from flutics.app_events where data->>'note' = 'a'`).Scan(&event))
	if _, err := j.s.ReplayEvent(ctx, j.wsA.ID, event, j.owner.ID); status(err) != 409 {
		t.Fatalf("replay: %v", err)
	}
	if n := j.dispatch(t); n != 0 {
		t.Fatalf("replay queued %d", n)
	}
}

func TestQueueSendRejects(t *testing.T) {
	j := setupJobs(t)
	for name, c := range map[string]struct {
		action, user, key string
		args              map[string]any
		want              int
	}{
		"no execute permission": {"add", j.viewer.ID, "", map[string]any{"note": "x"}, 403},
		"missing group":         {"approve", j.alice.ID, "", map[string]any{"note": "x"}, 403},
		"not queued":            {"flip", j.alice.ID, "", map[string]any{"name": "x"}, 404},
		"unknown action":        {"nope", j.alice.ID, "", nil, 404},
		"missing argument":      {"add", j.alice.ID, "", nil, 400},
		"unknown argument":      {"add", j.alice.ID, "", map[string]any{"note": "x", "other": 1}, 400},
		"wrong type":            {"add", j.alice.ID, "", map[string]any{"note": "x", "qty": "many"}, 400},
		"large arguments":       {"add", j.alice.ID, "", map[string]any{"note": strings.Repeat("x", maxQueueArgs)}, 400},
		"long dedupe key":       {"add", j.alice.ID, strings.Repeat("k", maxQueueDedupKey+1), map[string]any{"note": "x"}, 400},
	} {
		if err := j.s.Enqueue(ctx, j.app, c.action, c.args, c.user, c.key); status(err) != c.want {
			t.Errorf("%s: %v, want %d", name, err, c.want)
		}
	}
	if n := j.count(t, queued); n != 0 {
		t.Fatalf("rejected sends stored %d events", n)
	}
	var err error
	for i := 0; i < 61 && err == nil; i++ {
		err = j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "x"}, j.alice.ID, "same")
	}
	if status(err) != 429 {
		t.Fatalf("send limit: %v", err)
	}
}

func TestQueueRetriesAndRechecksTheSender(t *testing.T) {
	j := setupJobs(t)
	must(t, j.s.Enqueue(ctx, j.app, "approve", map[string]any{"note": "retried"}, j.carol.ID, ""))
	j.dispatch(t)
	if s := j.state(t, "retried"); s.Status != "retrying" || !strings.Contains(s.Error, "not ready") {
		t.Fatalf("%+v", s)
	}
	j.flip(t)
	j.due(t)
	j.dispatch(t)
	if s := j.state(t, "retried"); s.Status != "done" || s.Attempts != 2 || j.rows(t) != 1 {
		t.Fatalf("%+v rows %d", s, j.rows(t))
	}

	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "suspended"}, j.alice.ID, ""))
	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "demoted"}, j.bob.ID, ""))
	must(t, j.s.Enqueue(ctx, j.app, "approve", map[string]any{"note": "left"}, j.carol.ID, ""))
	_, err := j.s.DB.Exec(ctx, `update flutics.users set status = 'suspended' where id = $1`, j.alice.ID)
	must(t, err)
	must(t, j.s.SetSubjectRoles(ctx, j.wsA.ID, "user", j.bob.ID, []string{j.s.BuiltinRoleID(ctx, "Viewer")}))
	// Carol keeps the Member role directly but loses the required group.
	must(t, j.s.SetSubjectRoles(ctx, j.wsA.ID, "user", j.carol.ID, []string{j.s.BuiltinRoleID(ctx, "Member")}))
	_, err = j.s.DB.Exec(ctx, `delete from flutics.group_members where user_id = $1`, j.carol.ID)
	must(t, err)
	for range maxDeliveryAttempts {
		j.due(t)
		j.dispatch(t)
	}
	for note, want := range map[string]string{"suspended": "cannot run", "demoted": "apps:execute", "left": "sales-ops"} {
		if s := j.state(t, note); s.Status != "dead" || !strings.Contains(s.Error, want) {
			t.Errorf("%s: %+v", note, s)
		}
	}
	if n := j.rows(t); n != 1 {
		t.Fatalf("rows %d", n)
	}
}

func TestQueueSurvivesRepublish(t *testing.T) {
	j := setupJobs(t)
	must(t, j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "kept"}, j.alice.ID, ""))
	_, err := j.publish(t, j.wsA, j.owner, queueApp)
	must(t, err)
	if s := j.state(t, "kept"); s.Status != "pending" {
		t.Fatalf("republish: %+v", s)
	}
	off := strings.Replace(queueApp, "    rate_limit: 1000/min\n    queue: true\n  - id: approve", "    rate_limit: 1000/min\n  - id: approve", 1)
	_, err = j.publish(t, j.wsA, j.owner, off)
	must(t, err)
	if s := j.state(t, "kept"); s.Status != "parked" {
		t.Fatalf("removed: %+v", s)
	}
	if err := j.s.Enqueue(ctx, j.app, "add", map[string]any{"note": "x"}, j.alice.ID, ""); status(err) != 404 {
		t.Fatalf("send to a removed queue: %v", err)
	}
	_, err = j.publish(t, j.wsA, j.owner, queueApp)
	must(t, err)
	j.dispatch(t)
	if s := j.state(t, "kept"); s.Status != "done" || j.rows(t) != 1 {
		t.Fatalf("declared again: %+v", s)
	}
}
