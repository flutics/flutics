package core

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const actionRequireKindsApp = `
manifest: 1
name: Gated Actions
slug: gated-actions
agent: all
tables:
  items:
    columns:
      label: { type: text }
      status: { type: text, default: "open" }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
actions:
  - id: add
    kind: insert_data
    table: items
    require: sales-ops
    args: { label: {} }
  - id: touch
    kind: merge_data
    table: items
    require: sales-ops
    key: [id]
    args: { id: {}, label: {} }
  - id: merge
    kind: merge_data
    table: items
    require: sales-ops
    key: [label]
    upsert: true
    args: { label: {}, status: { optional: true } }
  - id: drop
    kind: delete_data
    table: items
    require: sales-ops
    key: [id]
    args: { id: {} }
  - id: bump
    kind: transaction
    require: sales-ops
    mutations:
      - kind: insert
        table: items
        args: { label: tick }
`

const actionRequireScheduleApp = `
manifest: 1
name: Sched Gated
slug: sched-gated
tables:
  items:
    columns: { label: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: tick
    kind: insert_data
    table: items
    require: sales-ops
    args: { label: {} }
schedules:
  - name: tick
    every: 1m
    groups: [finance]
    action: tick
    args: { label: scheduled }
`

const actionRequireImportCRM = `
manifest: 1
name: CRM
slug: crm-gated
exports:
  - name: create_note
    kind: action
    visibility: protected
    share_with: [app:report-gated]
  - name: log_note
    kind: action
    visibility: protected
    share_with: [app:report-gated]
tables:
  notes:
    columns: { body: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: create_note
    kind: insert_data
    table: notes
    require: sales-ops
    args: { body: {} }
  - id: log_note
    kind: transaction
    require: sales-ops
    mutations:
      - kind: insert
        table: notes
        args: { body: logged }
`

func TestActionRequireDataKinds(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, actionRequireKindsApp)
	must(t, err)
	app := pr.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)

	assertDenied := func(action string, args map[string]any) {
		t.Helper()
		_, err := f.s.RunAction(ctx, app, action, args, alice, nil)
		if status(err) != 403 || !strings.Contains(err.Error(), "missing required group sales-ops") {
			t.Fatalf("%s alice: %v", action, err)
		}
	}

	assertDenied("add", map[string]any{"label": "x"})
	assertDenied("bump", map[string]any{})

	add, err := f.s.RunAction(ctx, app, "add", map[string]any{"label": "seed"}, carol, nil)
	must(t, err)
	id := add.Rows[0]["id"].(string)

	assertDenied("touch", map[string]any{"id": id, "label": "nope"})
	assertDenied("merge", map[string]any{"label": "seed", "status": "done"})
	assertDenied("drop", map[string]any{"id": id})

	if _, err := f.s.RunAction(ctx, app, "touch", map[string]any{"id": id, "label": "ok"}, carol, nil); err != nil {
		t.Fatalf("touch carol: %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "merge", map[string]any{"label": "seed", "status": "done"}, carol, nil); err != nil {
		t.Fatalf("merge carol: %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "drop", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("drop carol: %v", err)
	}
}

func TestActionRequireImportedAction(t *testing.T) {
	f := setup(t)
	crm, err := f.publish(t, f.wsA, f.builder, actionRequireImportCRM)
	must(t, err)
	rep, err := f.publish(t, f.wsA, f.builder, `manifest: 1
name: Report
slug: report-gated
imports: [crm-gated.create_note, crm-gated.log_note]
queries:
  - id: q
    sql: "select 1"`)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)
	args := map[string]any{"body": "hi"}
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm-gated.create_note", args, alice, nil); status(err) != 403 {
		t.Fatalf("alice imported: %v", err)
	}
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm-gated.create_note", args, carol, nil); err != nil {
		t.Fatalf("carol imported: %v", err)
	}
	opts := &ActionRunOpts{IdempotencyKey: "imp-k1"}
	_, err = f.s.RunAction(ctx, rep.App.ID, "crm-gated.log_note", map[string]any{}, carol, opts)
	must(t, err)
	again, err := f.s.RunAction(ctx, rep.App.ID, "crm-gated.log_note", map[string]any{}, carol, opts)
	must(t, err)
	if !again.Replayed {
		t.Fatal("imported action ran twice for one idempotency key")
	}
	own, err := f.s.RunAction(ctx, crm.App.ID, "log_note", map[string]any{}, carol, opts)
	must(t, err)
	if own.Replayed {
		t.Fatal("a key used through an importing app replayed for the exporter's own call")
	}
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm-gated.log_note", map[string]any{}, alice, opts); status(err) != 403 {
		t.Fatalf("alice must not get the stored imported result: %v", err)
	}
}

func TestActionRequireBeforeIdempotentReplay(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, actionRequireKindsApp)
	must(t, err)
	carol := f.ident(t, f.carol, f.wsA)
	_, err = f.s.RunAction(ctx, pr.App.ID, "bump", map[string]any{}, carol, &ActionRunOpts{IdempotencyKey: "req-k1"})
	must(t, err)
	replay, err := f.s.RunAction(ctx, pr.App.ID, "bump", map[string]any{}, carol, &ActionRunOpts{IdempotencyKey: "req-k1"})
	must(t, err)
	if !replay.Replayed {
		t.Fatal("expected idempotent replay")
	}
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, pr.App.ID, "bump", map[string]any{}, alice, &ActionRunOpts{IdempotencyKey: "req-k1"}); status(err) != 403 {
		t.Fatalf("alice must not get the stored result: %v", err)
	}
}

func TestActionRequireOnSchedule(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, actionRequireScheduleApp)
	must(t, err)
	if !strings.Contains(fmt.Sprint(res.Validation.Warnings), "requires group sales-ops") {
		t.Fatalf("publish did not warn: %+v", res.Validation.Warnings)
	}
	now := time.Now().UTC().Add(2 * time.Minute)
	must(t, f.s.runSchedules(ctx, now))
	var st, errMsg string
	must(t, f.s.DB.QueryRow(ctx, `select last_status, last_error from flutics.app_schedules where app_id = $1 and name = 'tick'`, res.App.ID).Scan(&st, &errMsg))
	if st != "error" || !strings.Contains(errMsg, "missing required group sales-ops") {
		t.Fatalf("schedule outcome %q %q", st, errMsg)
	}
}

func TestActionRequireOnUpload(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Gated Files
slug: gated-files
uploads: { enabled: true }
tables:
  docs:
    columns: { doc: { type: file } }
    rls: { select: "true", insert: "true" }
actions:
  - id: add_doc
    kind: insert_data
    table: docs
    require: sales-ops
    args: { doc: { type: file, max_bytes: 1000, mime_types: [text/plain], allow_internal: true } }
`)
	must(t, err)
	if _, err := f.s.UploadPolicyFor(ctx, pr.App.ID, "add_doc", "doc", f.ident(t, f.alice, f.wsA)); status(err) != 403 {
		t.Fatalf("alice upload: %v", err)
	}
	_, err = f.s.UploadPolicyFor(ctx, pr.App.ID, "add_doc", "doc", f.ident(t, f.carol, f.wsA))
	must(t, err)
}
