package core

import (
	"strings"
	"testing"
	"time"
)

func TestDeliveryQuotaDeferred(t *testing.T) {
	f := setup(t)
	mustSetQuota(t, f.s, "workspace", f.wsA.ID, QuotaDeliveriesPerMinute, 1)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	owner := f.ident(t, f.owner, f.wsA)
	const consumer = `
manifest: 1
name: Bill
slug: bill
tables:
  taken: { columns: { k: { type: text } }, rls: { select: "true", insert: "true" } }
actions:
  - id: take
    kind: insert_data
    table: taken
    args: { k: {} }
exports:
  - { name: take, kind: action, share_with: [app:shop] }
subscribes:
  - on: shop.order_created.v1
    action: take
    args: { k: "{{event.id}}" }
`
	_, err = f.publish(t, f.wsA, f.owner, consumer)
	must(t, err)
	_, err = f.s.RunAction(ctx, shop, "create_order", map[string]any{"ref": "A"}, owner, nil)
	must(t, err)
	if n, _ := f.s.DispatchDeliveries(ctx); n < 1 {
		t.Fatalf("first delivery %d", n)
	}
	_, err = f.s.RunAction(ctx, shop, "create_order", map[string]any{"ref": "B"}, owner, nil)
	must(t, err)
	n, err := f.s.DispatchDeliveries(ctx)
	must(t, err)
	if n < 1 {
		t.Fatalf("expected second claim deferred/run, got %d", n)
	}
	var status string
	var attempts int
	var lastErr *string
	must(t, f.s.DB.QueryRow(ctx, `select status, attempts, last_error from flutics.event_deliveries order by updated_at desc limit 1`).
		Scan(&status, &attempts, &lastErr))
	if status == "dead" {
		t.Fatalf("delivery went dead")
	}
	if lastErr == nil || !strings.Contains(*lastErr, "deliveries_per_minute") {
		t.Fatalf("last_error %v", lastErr)
	}
	if attempts > 1 {
		t.Fatalf("attempts %d want 1 after defer", attempts)
	}
	_, err = f.s.DB.Exec(ctx, `update flutics.usage_counters set period = $1 where metric = $2`,
		time.Now().UTC().Add(-2*time.Minute).Format("2006-01-02T15:04"), QuotaDeliveriesPerMinute)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set next_attempt_at = now() where status = 'retrying'`)
	must(t, err)
	if n, _ := f.s.DispatchDeliveries(ctx); n < 1 {
		t.Fatal("delivery did not run after minute")
	}
}
