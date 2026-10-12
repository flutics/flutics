package core

import (
	"testing"
)

const invoiceApp = `
manifest: 1
name: Billing
slug: billing
sequences:
  - name: inv_no
    mask: "INV-{0000}"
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
      - kind: update
        table: invoices
        where: "id = :invoice_id"
        set:
          status: issued
          number: ":number"
          version: { increment: 1 }
    audit:
      event: invoice.issued
      payload:
        invoice_id: ":invoice_id"
`

func TestTransactionIssueInvoice(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.alice, invoiceApp)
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

	if _, err := f.s.RunAction(ctx, app, "issue", map[string]any{"invoice_id": invID, "expected_version": 1}, carol, nil); status(err) != 422 {
		t.Fatalf("second issue want 422, got %v", err)
	}

	var auditCount int
	f.s.DB.QueryRow(ctx, `select count(*) from meadow.event_outbox where event->>'type' = 'invoice.issued'`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("audit events in outbox: %d", auditCount)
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
	_, err := f.publish(t, f.wsA, f.alice, yaml)
	if err == nil {
		t.Fatal("publish should fail validation")
	}
}
