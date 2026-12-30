package core

import (
	"strings"
	"testing"
)

const billingSub = `
manifest: 1
name: Billing
slug: billing
tables:
  rows:
    columns: { ref: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: open_v1
    kind: insert_data
    table: rows
    args: { ref: {} }
exports:
  - { name: open_v1, kind: action, share_with: [app:shop] }
subscribes:
  - on: shop.order_confirmed.v1
    action: open_v1
    args: { ref: "{{data.ref}}" }
`

func TestPublishSubscriberBeforeEmitter(t *testing.T) {
	f := setup(t)
	r, err := f.publish(t, f.wsA, f.owner, billingSub)
	must(t, err)
	billing := r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	if n := f.count(t, `select count(*) from flutics.event_subscriptions where consumer_app_id = $1 and event_type = 'shop.order_confirmed.v1' and active`, billing); n != 1 {
		t.Fatalf("subscription rows %d", n)
	}
	id := f.newOrder(t, shop, "SO-early")
	owner := f.ident(t, f.owner, f.wsA)
	_, err = f.s.RunAction(ctx, shop, "confirm", map[string]any{"order_id": id}, owner, nil)
	must(t, err)
	if n := f.count(t, `select count(*) from flutics.app_events where type = 'shop.order_confirmed.v1'`); n != 1 {
		t.Fatalf("events %d", n)
	}
	n, err := f.s.DispatchDeliveries(ctx)
	must(t, err)
	if n != 1 {
		t.Fatalf("delivered %d", n)
	}
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, billing).Scan(&schema))
	if n := f.count(t, `select count(*) from `+schema+`.rows where ref = 'SO-early'`); n != 1 {
		t.Fatalf("billing rows %d", n)
	}
}

const shopNoRefOnConfirm = `
manifest: 1
name: Shop
slug: shop
tables:
  orders:
    columns:
      ref: { type: text, required: true }
      status: { type: enum, values: [draft, confirmed], default: draft }
    rls: { select: "true", insert: "true", update: "true" }
actions:
  - id: create_order
    kind: insert_data
    table: orders
    args: { ref: {} }
  - id: confirm
    kind: transaction
    args: { order_id: { type: uuid, required: true } }
    mutations:
      - kind: update
        table: orders
        where: "id = :order_id"
        set: { status: confirmed }
    emits:
      - type: shop.order_confirmed.v1
        schema:
          - { name: order_id, type: uuid, required: true }
          - { name: lines, type: json, required: true }
        sql: |
          select id::text as subject, id::text as correlation_id, 'confirmed:' || id::text as dedupe_key,
                 jsonb_build_object('order_id', id, 'lines', '[]'::jsonb) as data
          from orders where id = :order_id and status = 'confirmed'
`

func TestPublishEmitterRejectsPendingSubscriberSchema(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, billingSub)
	must(t, err)
	_, err = f.publish(t, f.wsA, f.owner, shopNoRefOnConfirm)
	if err == nil || !strings.Contains(err.Error(), "schema change breaks subscriber billing") || !strings.Contains(err.Error(), "data.ref") {
		t.Fatalf("want subscriber schema rejection, got %v", err)
	}
}

func TestPublishEmitSQLChecked(t *testing.T) {
	f := setup(t)
	bad := strings.Replace(shopApp, "from orders", "from orders o join missing m on true", 1)
	_, err := f.publish(t, f.wsA, f.owner, bad)
	if err == nil {
		t.Fatal("expected bad emit sql to fail publish")
	}
}

func TestEmitPayloadSchema422(t *testing.T) {
	f := setup(t)
	const emitShop = `
manifest: 1
name: Shop
slug: shop
tables:
  orders:
    columns:
      ref: { type: text, required: true }
      status: { type: enum, values: [draft, confirmed], default: draft }
    rls: { select: "true", insert: "true", update: "true" }
actions:
  - id: create_order
    kind: insert_data
    table: orders
    args: { ref: {} }
  - id: confirm
    kind: transaction
    args:
      order_id: { type: uuid, required: true }
      fail: { type: boolean, default: false }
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
        sql: |
          select id::text as subject, id::text as correlation_id, 'confirmed:' || id::text as dedupe_key,
                 jsonb_build_object('order_id', id, 'ref', case when :fail::boolean then null else ref end) as data
          from orders where id = :order_id and status = 'confirmed'
        required: [order_id, ref]
`
	r, err := f.publish(t, f.wsA, f.owner, emitShop)
	must(t, err)
	app := r.App.ID
	id := f.newOrder(t, app, "SO-9")
	owner := f.ident(t, f.owner, f.wsA)
	_, err = f.s.RunAction(ctx, app, "confirm", map[string]any{"order_id": id, "fail": true}, owner, nil)
	if err == nil || !strings.Contains(err.Error(), "data.ref") {
		t.Fatalf("want 422 payload error, got %v", err)
	}
}
