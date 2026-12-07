package core

import (
	"fmt"
	"testing"
)

const aggApp = `
manifest: 1
name: Agg
slug: agg-app
tables:
  sales:
    columns:
      region: { type: text, required: true }
      amount: { type: number, required: true }
      owner_id: { type: user, default: $user_id }
      placed: { type: timestamp, required: true }
    rls:
      select: "owner_id = current_user_id()"
      insert: "owner_id = current_user_id()"
queries:
  - id: by_month
    rate_limit: 1000/min
    args:
      region: { type: text, optional: true }
    aggregate:
      table: sales
      bucket: { column: placed, by: month, as: month }
      metrics:
        - { fn: sum, column: amount, as: total }
        - { fn: count, as: n }
        - { fn: max, column: amount, as: biggest }
      filters:
        - { column: region, op: eq, arg: region }
  - id: by_region
    rate_limit: 1000/min
    aggregate:
      table: sales
      group_by: [region]
      limit: 2
      metrics:
        - { fn: avg, column: amount, as: mean }
actions:
  - id: add_sale
    kind: insert_data
    table: sales
    args: { region: {}, amount: {}, placed: {} }
    rate_limit: 1000/min
`

func TestAggregateQueryRLSBucketsAndCaps(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, aggApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	add := func(id *Identity, region string, amount int, placed string) {
		_, err := f.s.RunAction(ctx, app, "add_sale", map[string]any{"region": region, "amount": amount, "placed": placed}, id, nil)
		must(t, err)
	}
	add(alice, "emea", 10, "2026-01-05T00:00:00Z")
	add(alice, "emea", 30, "2026-01-20T00:00:00Z")
	add(alice, "apac", 5, "2026-02-02T00:00:00Z")
	add(bob, "emea", 1000, "2026-01-07T00:00:00Z")

	q, err := f.s.RunQuery(ctx, app, "by_month", nil, alice)
	must(t, err)
	if q.RowCount != 2 {
		t.Fatalf("want 2 month buckets, got %d: %v", q.RowCount, q.Rows)
	}
	jan := fmt.Sprint(q.Rows[0]["total"], q.Rows[0]["n"], q.Rows[0]["biggest"])
	if jan != "40 2 30" { // bob's 1000 is hidden by RLS
		t.Fatalf("january aggregate = %q (rows %v)", jan, q.Rows)
	}
	q, err = f.s.RunQuery(ctx, app, "by_month", map[string]any{"region": "apac"}, alice)
	must(t, err)
	if q.RowCount != 1 || fmt.Sprint(q.Rows[0]["n"]) != "1" {
		t.Fatalf("filtered rows: %v", q.Rows)
	}
	q, err = f.s.RunQuery(ctx, app, "by_month", nil, bob)
	must(t, err)
	if q.RowCount != 1 || fmt.Sprint(q.Rows[0]["total"]) != "1000" {
		t.Fatalf("bob sees %v", q.Rows)
	}

	// cap: three regions would exist for alice+bob combined; declared limit 2 applies.
	add(alice, "amer", 1, "2026-03-01T00:00:00Z")
	q, err = f.s.RunQuery(ctx, app, "by_region", nil, alice)
	must(t, err)
	if q.RowCount != 2 {
		t.Fatalf("declared limit 2, got %d rows", q.RowCount)
	}
	// the server cap still bounds a larger declared limit
	f.s.Cfg.DefaultMaxRows, f.s.Cfg.MaxRows = 1, 1
	q, err = f.s.RunQuery(ctx, app, "by_region", nil, alice)
	must(t, err)
	if q.RowCount != 1 || !q.Truncated {
		t.Fatalf("server cap: rows=%d truncated=%v", q.RowCount, q.Truncated)
	}
}

func TestAggregatePublishRejectsBadDeclaration(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, `
manifest: 1
name: Bad
slug: agg-bad
tables:
  t:
    columns: { name: { type: text } }
    rls: { select: "true" }
queries:
  - id: q
    rate_limit: 10/min
    aggregate: { table: t, metrics: [{ fn: sum, column: name, as: s }] }
`)
	if err == nil {
		t.Fatal("publish should reject sum over a text column")
	}
}
