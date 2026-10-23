package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meadow-platform/meadow/internal/events"
)

const invoiceApp = `
manifest: 1
name: Billing
slug: billing
sequences:
  - name: inv_no
    mask: "INV-{0000}"
state_machines:
  invoice:
    table: invoices
    field: status
    transitions:
      draft: { issue: issued }
tables:
  invoices:
    columns:
      status: { type: enum, values: [draft, issued], default: draft }
      version: { type: int, default: 0 }
      number: { type: text }
    rls:
      select: "true"
      insert: "true"
      update: "true"
queries:
  - id: one
    sql: "select id, status, version, number from invoices where id = :id"
    args:
      id: { type: uuid }
actions:
  - id: create
    kind: insert_data
    table: invoices
    args:
      status: { type: enum, values: [draft, issued], default: draft }
  - id: issue
    kind: transaction
    require: sales-ops
    args:
      invoice_id: { type: uuid, required: true }
      expected_version: { type: int, required: true }
    assertions:
      - id: is_draft
        sql: "select status = 'draft' and version = :expected_version from invoices where id = :invoice_id for update"
        error: { code: NOT_DRAFT, message: "invoice is not issuable" }
    mutations:
      - kind: sequence.next
        sequence: inv_no
        into: number
      - kind: transition
        machine: invoice
        row: invoice_id
        event: issue
      - kind: update
        table: invoices
        where: "id = :invoice_id"
        set:
          number: ":number"
    audit:
      event: invoice.issued
      payload:
        invoice_id: ":invoice_id"
`

func TestTransactionIssueInvoice(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	pr, err := f.publish(t, f.wsA, f.builder, invoiceApp)
	must(t, err)
	app := pr.App.ID
	create, err := f.s.RunAction(ctx, app, "create", map[string]any{}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	if create.RowCount != 1 {
		t.Fatalf("create rows: %d", create.RowCount)
	}
	invID := create.Rows[0]["id"].(string)

	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, app, "issue", map[string]any{"invoice_id": invID, "expected_version": 0}, alice, nil); status(err) != 403 {
		t.Fatalf("alice should lack sales-ops, got %v", err)
	}

	carol := f.ident(t, f.carol, f.wsA)
	_, err = f.s.RunAction(ctx, app, "issue", map[string]any{"invoice_id": invID, "expected_version": 0}, carol, &ActionRunOpts{IdempotencyKey: "k1"})
	must(t, err)
	replay, err := f.s.RunAction(ctx, app, "issue", map[string]any{"invoice_id": invID, "expected_version": 0}, carol, &ActionRunOpts{IdempotencyKey: "k1"})
	must(t, err)
	if !replay.Replayed {
		t.Fatal("expected replayed result")
	}

	q, err := f.s.RunQuery(ctx, app, "one", map[string]any{"id": invID}, alice)
	must(t, err)
	if q.Rows[0]["status"] != "issued" || q.Rows[0]["number"] != "INV-0001" {
		t.Fatalf("invoice: %+v", q.Rows[0])
	}
	switch v := q.Rows[0]["version"].(type) {
	case int32:
		if v != 1 {
			t.Fatalf("version bumped: %d", v)
		}
	case int64:
		if v != 1 {
			t.Fatalf("version bumped: %d", v)
		}
	default:
		t.Fatalf("version bumped: %T %v", v, v)
	}

	if _, err := f.s.RunAction(ctx, app, "issue", map[string]any{"invoice_id": invID, "expected_version": 1}, carol, nil); status(err) != 422 {
		t.Fatalf("second issue want 422, got %v", err)
	}

	var auditCount int
	f.s.DB.QueryRow(ctx, `select count(*) from meadow.event_outbox where event->>'type' = 'invoice.issued'`).Scan(&auditCount)
	if auditCount < 1 {
		t.Fatalf("audit events in outbox: %d", auditCount)
	}
	var transitionCount int
	f.s.DB.QueryRow(ctx, `select count(*) from meadow.event_outbox where event->>'type' = 'invoice.issue'`).Scan(&transitionCount)
	if transitionCount != 1 {
		t.Fatalf("transition audit events: %d", transitionCount)
	}
}

const moveIssueApp = `
manifest: 1
name: Move
slug: move-opt-sprint
state_machines:
  issue:
    table: issues
    field: status
    transitions:
      backlog: { to_todo: todo }
      todo: { to_backlog: backlog }
tables:
  issues:
    columns:
      title: { type: text }
      status: { type: enum, values: [backlog, todo], default: backlog }
      position: { type: number, default: 0 }
      sprint_id: { type: uuid }
    rls:
      select: "true"
      insert: "true"
      update: "true"
queries:
  - id: one
    sql: "select id, status, position, sprint_id from issues where id = :id"
    args:
      id: { type: uuid }
actions:
  - id: create
    kind: insert_data
    table: issues
    args:
      title: { type: text, required: true }
  - id: move
    kind: transaction
    args:
      id: { type: uuid, required: true }
      from_status: { type: enum, values: [backlog, todo], required: true }
      status: { type: enum, values: [backlog, todo], required: true }
      position: { type: number, required: true }
      sprint_id: { type: uuid, optional: true }
      transition_event: { type: text, required: true, max_length: 40 }
    assertions:
      - id: row
        sql: "select status = :from_status from issues where id = :id for update"
        error: { code: STALE, message: "stale" }
    mutations:
      - kind: transition
        machine: issue
        row: id
        event: ":transition_event"
      - kind: update
        table: issues
        where: "id = :id"
        set:
          position: ":position"
          sprint_id: ":sprint_id"
`

const startSprintApp = `
manifest: 1
name: Sprint
slug: sprint-opt
tables:
  sprints:
    columns:
      board_id: { type: uuid, required: true }
      name:     { type: text, required: true }
      state:    { type: enum, values: [planned, active, completed], default: planned }
    rls:
      select: "true"
      insert: "true"
      update: "true"
actions:
  - id: create
    kind: insert_data
    table: sprints
    args:
      board_id: { type: uuid, required: true }
      name:     { type: text, required: true }
  - id: start
    kind: transaction
    args:
      board_id:  { type: uuid, required: true }
      sprint_id: { type: uuid, required: true }
    mutations:
      - kind: update
        optional: true
        table: sprints
        where: "board_id = :board_id and state = 'active'"
        set:
          state: completed
      - kind: update
        table: sprints
        where: "id = :sprint_id and board_id = :board_id"
        set:
          state: active
queries:
  - id: one
    sql: "select state from sprints where id = :id"
    args:
      id: { type: uuid }
`

func TestTransactionOptionalUpdateMutation(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	pr, err := f.publish(t, f.wsA, f.builder, startSprintApp)
	must(t, err)
	app := pr.App.ID
	board := "00000000-0000-4000-8000-000000000001"
	who := f.ident(t, f.alice, f.wsA)
	create, err := f.s.RunAction(ctx, app, "create", map[string]any{"board_id": board, "name": "S1"}, who, nil)
	must(t, err)
	sid := create.Rows[0]["id"].(string)
	_, err = f.s.RunAction(ctx, app, "start", map[string]any{"board_id": board, "sprint_id": sid}, who, nil)
	must(t, err)
	q, err := f.s.RunQuery(ctx, app, "one", map[string]any{"id": sid}, who)
	must(t, err)
	if q.Rows[0]["state"] != "active" {
		t.Fatalf("state: %+v", q.Rows[0])
	}
}

func TestTransactionMoveIssueWithoutSprint(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	pr, err := f.publish(t, f.wsA, f.builder, moveIssueApp)
	must(t, err)
	app := pr.App.ID
	who := f.ident(t, f.alice, f.wsA)

	create, err := f.s.RunAction(ctx, app, "create", map[string]any{"title": "backlog item"}, who, nil)
	must(t, err)
	id := create.Rows[0]["id"].(string)

	_, err = f.s.RunAction(ctx, app, "move", map[string]any{
		"id": id, "from_status": "backlog", "status": "todo", "position": 2000, "transition_event": "to_todo",
	}, who, nil)
	must(t, err)

	q, err := f.s.RunQuery(ctx, app, "one", map[string]any{"id": id}, who)
	must(t, err)
	if q.Rows[0]["status"] != "todo" {
		t.Fatalf("status: %+v", q.Rows[0])
	}
	if pos, _ := q.Rows[0]["position"].(float64); pos != 2000 {
		t.Fatalf("position: %+v", q.Rows[0]["position"])
	}
	if q.Rows[0]["sprint_id"] != nil {
		t.Fatalf("sprint_id should stay null: %+v", q.Rows[0]["sprint_id"])
	}
}

func TestAfterCommitWebhook(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	f := setup(t)
	eventsOutbox(f)
	f.s.Cfg.WebhookAllow = []string{"127.0.0.1"}
	yaml := `
manifest: 1
name: Hook
slug: hook-app
tables:
  items:
    columns:
      title: text
    rls:
      select: "true"
      insert: "true"
actions:
  - id: touch
    kind: transaction
    args:
      title: { type: text, required: true }
    mutations:
      - kind: insert
        table: items
        args:
          title: ":title"
    after_commit:
      - webhook:
          method: POST
          url: "` + srv.URL + `"
          body: { ok: true }
`
	pr, err := f.publish(t, f.wsA, f.builder, yaml)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "touch", map[string]any{"title": "hi"}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	ob := f.s.Bus.Queue().(*events.Outbox)
	n, err := ob.DispatchOnce(ctx, func(c2 context.Context, d events.Delivery) error {
		if err := f.s.persistEvent(c2, d.Event, d.Attempt); err != nil {
			return err
		}
		return f.s.deliverEventWebhook(c2, d.Event, d.Attempt)
	})
	must(t, err)
	if n == 0 {
		t.Fatal("expected outbox dispatch")
	}
	if hits.Load() != 1 {
		t.Fatalf("webhook hits: %d", hits.Load())
	}
}

func eventsOutbox(f *fixture) *events.Outbox {
	if f.s.Bus == nil {
		f.s.Bus = f.s.InitEvents(events.NewOutbox(f.s.DB, "test"))
		return f.s.Bus.Queue().(*events.Outbox)
	}
	ob, ok := f.s.Bus.Queue().(*events.Outbox)
	if !ok {
		f.s.Bus = f.s.InitEvents(events.NewOutbox(f.s.DB, "test"))
		ob = f.s.Bus.Queue().(*events.Outbox)
	}
	return ob
}

const insertIntoApp = `
manifest: 1
name: Links
slug: links
tables:
  parents:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
  children:
    columns:
      parent_id: { type: ref, table: parents, required: true }
      label: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: child_by_label
    sql: "select id, parent_id, label from children where label = :label"
    args:
      label: { type: text }
actions:
  - id: create_child
    kind: transaction
    args:
      title: { type: text, required: true }
      label: { type: text, required: true }
    mutations:
      - kind: insert
        table: parents
        into: parent_id
        args:
          title: ":title"
      - kind: insert
        table: children
        args:
          parent_id: ":parent_id"
          label: ":label"
`

func TestTransactionInsertIntoStepVar(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, insertIntoApp)
	must(t, err)
	app := pr.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	res, err := f.s.RunAction(ctx, app, "create_child", map[string]any{"title": "p", "label": "c"}, alice, nil)
	must(t, err)
	if res.RowCount != 2 {
		t.Fatalf("rows: %d", res.RowCount)
	}
	q, err := f.s.RunQuery(ctx, app, "child_by_label", map[string]any{"label": "c"}, alice)
	must(t, err)
	if len(q.Rows) != 1 {
		t.Fatalf("child rows: %d", len(q.Rows))
	}
	if q.Rows[0]["label"] != "c" {
		t.Fatalf("child: %+v", q.Rows[0])
	}
	if q.Rows[0]["parent_id"] == nil || q.Rows[0]["parent_id"] == "" {
		t.Fatalf("parent_id not set: %+v", q.Rows[0])
	}
}

func TestTransactionAssertionRejectsWriteSQL(t *testing.T) {
	yaml := `
manifest: 1
name: X
slug: tx-bad
tables:
  items:
    columns:
      title: text
    rls:
      select: "true"
actions:
  - id: bad
    kind: transaction
    args:
      title: text
    assertions:
      - id: x
        sql: "insert into items (title) values ('nope') returning true"
        error: { code: X, message: "nope" }
    mutations: []
`
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.builder, yaml)
	if err == nil {
		t.Fatal("publish should fail validation")
	}
}
