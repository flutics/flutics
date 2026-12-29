package core

import (
	"strings"
	"testing"
)

func TestPublishSubscriberBeforeEmitter(t *testing.T) {
	f := setup(t)
	const billing = `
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
	_, err := f.publish(t, f.wsA, f.owner, billing)
	if err == nil || !strings.Contains(err.Error(), "publish the emitter first") {
		t.Fatalf("want emitter-first error, got %v", err)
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
