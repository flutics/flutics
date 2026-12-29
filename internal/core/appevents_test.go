package core

import "testing"

const shopApp = `
manifest: 1
name: Shop
slug: shop
tables:
  orders:
    columns:
      ref: { type: text, required: true }
      status: { type: enum, values: [draft, confirmed], default: draft }
    rls:
      select: "true"
      insert: "true"
      update: "true"
actions:
  - id: create_order
    kind: insert_data
    table: orders
    args: { ref: {} }
    rate_limit: 1000/min
    emits:
      - type: shop.order_created.v1
        schema:
          - { name: ref, type: text, required: true }
        sql: "select id::text as subject, id::text as correlation_id, jsonb_build_object('ref', ref) as data from orders where ref = :ref"
  - id: confirm
    kind: transaction
    args:
      order_id: { type: uuid, required: true }
      fail: { type: boolean, default: false }
    rate_limit: 1000/min
    mutations:
      - kind: update
        table: orders
        where: "id = :order_id"
        set: { status: confirmed }
    emits:
      - type: shop.order_confirmed.v1
        schema:
          - { name: order_id, type: uuid, required: true }
          - { name: ref, type: text, required: true }
          - { name: lines, type: json, required: true }
        sql: |
          select id::text as subject, id::text as correlation_id, 'confirmed:' || id::text as dedupe_key,
                 jsonb_build_object('order_id', id, 'ref', case when :fail::boolean then null else ref end,
                   'lines', jsonb_build_array(
                     jsonb_build_object('line_id', 'a', 'qty', 2, 'produced', true),
                     jsonb_build_object('line_id', 'b', 'qty', 1, 'produced', false),
                     jsonb_build_object('line_id', 'c', 'qty', 3, 'produced', true))) as data
          from orders where id = :order_id and status = 'confirmed'
`

// newOrder creates a draft order and returns its id.
func (f *fixture) newOrder(t *testing.T, app, ref string) string {
	t.Helper()
	r, err := f.s.RunAction(ctx, app, "create_order", map[string]any{"ref": ref}, f.ident(t, f.owner, f.wsA), nil)
	must(t, err)
	return r.Rows[0]["id"].(string)
}

func (f *fixture) count(t *testing.T, sql string, args ...any) (n int) {
	t.Helper()
	must(t, f.s.DB.QueryRow(ctx, sql, args...).Scan(&n))
	return n
}

func TestEmitsAreTransactional(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	app := res.App.ID
	id := f.newOrder(t, app, "SO-1")
	const byType = `select count(*) from flutics.app_events where type = $1`
	if n := f.count(t, byType, "shop.order_created.v1"); n != 1 {
		t.Fatalf("created events %d", n)
	}
	owner := f.ident(t, f.owner, f.wsA)
	// A payload that misses a required key aborts the whole action.
	_, err = f.s.RunAction(ctx, app, "confirm", map[string]any{"order_id": id, "fail": true}, owner, nil)
	if err == nil {
		t.Fatal("expected the missing key to fail the action")
	}
	if n := f.count(t, `select count(*) from flutics.app_events where type = 'shop.order_confirmed.v1'`); n != 0 {
		t.Fatalf("rolled back action left %d events", n)
	}
	var schema, status string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, app).Scan(&schema))
	must(t, f.s.DB.QueryRow(ctx, `select status from `+schema+`.orders where id = $1`, id).Scan(&status))
	if status != "draft" {
		t.Fatalf("status %s", status)
	}
	for range 2 { // same dedupe_key: one event
		_, err = f.s.RunAction(ctx, app, "confirm", map[string]any{"order_id": id}, owner, nil)
		must(t, err)
	}
	if n := f.count(t, byType, "shop.order_confirmed.v1"); n != 1 {
		t.Fatalf("confirmed events %d", n)
	}
	// The app's runtime role cannot touch the outbox.
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `set local role `+schema+`_rt`)
	must(t, err)
	if _, err = tx.Exec(ctx, `select 1 from flutics.app_events`); err == nil {
		t.Fatal("app role can read the outbox")
	}
}
