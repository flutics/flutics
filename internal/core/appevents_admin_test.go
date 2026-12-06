package core

import (
	"context"
	"strings"
	"testing"
)

// consumerApp stands for one order-to-cash consumer: it records an order once
// and answers DUPLICATE to a repeat. down.on makes it fail.
const consumerApp = `
manifest: 1
name: NAME
slug: NAME
tables:
  taken:
    columns: { key: { type: text } }
    rls: { select: "true", insert: "true" }
  down:
    columns: { on_: { type: text } }
    rls: { select: "true", insert: "true", delete: "true" }
actions:
  - id: take_v1
    kind: transaction
    args: { key: { type: text, required: true } }
    assertions:
      - id: up
        sql: "select not exists(select 1 from down)"
        error: { code: NOT_READY, message: "down" }
      - id: fresh
        sql: "select not exists(select 1 from taken where key = :key)"
        error: { code: DUPLICATE, message: "already taken" }
    mutations:
      - kind: insert
        table: taken
        args: { key: ":key" }
  - id: break
    kind: insert_data
    table: down
    args: { on_: {} }
exports:
  - { name: take_v1, kind: action, share_with: [app:shop] }
subscribes:
  - on: shop.order_confirmed.v1
    action: take_v1
    args: { key: "{{event.id}}:NAME" }
`

func TestAppEventsOrderToCash(t *testing.T) {
	f := setup(t)
	apps, schemas := map[string]string{}, map[string]string{}
	for _, name := range []string{"inventory", "production", "billing"} {
		r, err := f.publish(t, f.wsA, f.owner, strings.ReplaceAll(consumerApp, "NAME", name))
		must(t, err)
		apps[name] = r.App.ID
		var schema string
		must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, r.App.ID).Scan(&schema))
		schemas[name] = schema
	}
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	owner := f.ident(t, f.owner, f.wsA)
	confirm := func(ref string) {
		t.Helper()
		id := f.newOrder(t, shop, ref)
		_, err := f.s.RunAction(ctx, shop, "confirm", map[string]any{"order_id": id}, owner, nil)
		must(t, err)
	}
	dispatch := func() int {
		t.Helper()
		_, err := f.s.DB.Exec(ctx, `update flutics.event_deliveries set next_attempt_at = now() where status = 'retrying'`)
		must(t, err)
		n, err := f.s.DispatchDeliveries(ctx)
		must(t, err)
		return n
	}
	taken := func(name string) int { return f.count(t, `select count(*) from `+schemas[name]+`.taken`) }
	overview := func(name string) EventSubscription {
		t.Helper()
		o, err := f.s.EventOverview(ctx, f.wsA.ID)
		must(t, err)
		for _, s := range o.Subscriptions {
			if s.App == name {
				return s
			}
		}
		t.Fatalf("no subscription for %s", name)
		return EventSubscription{}
	}

	_, err = f.s.RunAction(ctx, apps["billing"], "break", map[string]any{"on_": "x"}, owner, nil)
	must(t, err)
	confirm("SO-1")
	const confirmed = `select count(*) from flutics.app_events where type = 'shop.order_confirmed.v1'`
	if n := f.count(t, confirmed); n != 1 {
		t.Fatalf("outbox rows %d", n)
	}
	if n := f.count(t, `select count(*) from flutics.event_deliveries`); n != 3 {
		t.Fatalf("deliveries %d", n)
	}
	// A worker dies holding a claim: nothing is lost, nothing applied twice.
	d, err := f.s.claimDelivery(ctx)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set locked_until = now(), next_attempt_at = now() where id = $1`, d.ID)
	must(t, err)
	// The failing consumer dead-letters while the others apply once.
	for range maxDeliveryAttempts + 1 {
		dispatch()
	}
	if taken("inventory") != 1 || taken("production") != 1 || taken("billing") != 0 {
		t.Fatalf("applied %d %d %d", taken("inventory"), taken("production"), taken("billing"))
	}
	dead, err := f.s.EventDeliveries(ctx, f.wsA.ID, "", 0)
	must(t, err)
	if len(dead) != 1 || dead[0].App != "billing" || dead[0].LastError == nil || overview("billing").Dead != 1 {
		t.Fatalf("dead letters %+v", dead)
	}
	if s := overview("billing"); s.LastStatus != "dead" || s.LastRunAt == nil {
		t.Fatalf("billing last run %+v", s)
	}
	if s := overview("inventory"); s.LastStatus != "done" || s.LastRunAt == nil {
		t.Fatalf("inventory last run %+v", s)
	}
	// Another workspace cannot see or touch it.
	if other, err := f.s.EventDeliveries(ctx, f.wsB.ID, "dead", 0); err != nil || len(other) != 0 {
		t.Fatalf("leaked %v %v", other, err)
	}
	if err := f.s.RetryEventDelivery(ctx, f.wsB.ID, dead[0].ID, f.owner.ID); status(err) != 404 {
		t.Fatalf("cross-workspace retry: %v", err)
	}
	if _, err := f.s.ReplayEvent(ctx, f.wsB.ID, dead[0].EventID, f.owner.ID); status(err) != 404 {
		t.Fatalf("cross-workspace replay: %v", err)
	}
	if err := f.s.SetEventSubscription(ctx, f.wsB.ID, dead[0].SubscriptionID, false, f.owner.ID); status(err) != 404 {
		t.Fatalf("cross-workspace pause: %v", err)
	}
	// Manual retry succeeds once the consumer is back.
	_, err = f.s.DB.Exec(ctx, `truncate `+schemas["billing"]+`.down`) // forced RLS would hide the row from a delete
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set created_at = now() - interval '80 days' where id = $1`, dead[0].ID)
	must(t, err)
	must(t, f.s.RetryEventDelivery(ctx, f.wsA.ID, dead[0].ID, f.owner.ID))
	if s := overview("billing"); s.Pending != 1 || s.OldestPending > 60 {
		t.Fatalf("a retry kept its old age %+v", s)
	}
	if err := f.s.RetryEventDelivery(ctx, f.wsA.ID, dead[0].ID, f.owner.ID); status(err) != 409 {
		t.Fatalf("retry of a queued delivery: %v", err)
	}
	dispatch()
	if taken("billing") != 1 {
		t.Fatalf("billing %d", taken("billing"))
	}
	// Pause keeps the backlog; resume drains it.
	inv := overview("inventory")
	must(t, f.s.SetEventSubscription(ctx, f.wsA.ID, inv.ID, false, f.owner.ID))
	confirm("SO-2")
	dispatch()
	if s := overview("inventory"); s.Enabled || s.Pending != 1 || taken("inventory") != 1 || taken("production") != 2 {
		t.Fatalf("paused %+v", s)
	}
	must(t, f.s.SetEventSubscription(ctx, f.wsA.ID, inv.ID, true, f.owner.ID))
	dispatch()
	if taken("inventory") != 2 {
		t.Fatalf("resumed %d", taken("inventory"))
	}
	// Replay reaches every consumer and changes nothing.
	n, err := f.s.ReplayEvent(ctx, f.wsA.ID, dead[0].EventID, f.owner.ID)
	must(t, err)
	if n != 3 || dispatch() != 3 || taken("inventory") != 2 || taken("production") != 2 || taken("billing") != 2 {
		t.Fatalf("replay queued %d, applied %d %d %d", n, taken("inventory"), taken("production"), taken("billing"))
	}
	if s := overview("billing"); s.Done != 2 || s.Dead != 0 {
		t.Fatalf("counters %+v", s)
	}
	o, err := f.s.EventOverview(ctx, f.wsA.ID)
	must(t, err)
	if len(o.Types) != 2 || o.Types[0].Type != "shop.order_confirmed.v1" || o.Types[0].Events != 2 || o.Types[0].Subscriptions != 3 {
		t.Fatalf("types %+v", o.Types)
	}

	// Retention keeps unfinished and dead events and prunes the finished ones.
	_, err = f.s.DB.Exec(ctx, `update flutics.app_events set created_at = now() - interval '100 days'`)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set updated_at = now() - interval '100 days'`)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set status = 'dead' where event_id = $1 and consumer_app_id = $2`, dead[0].EventID, apps["billing"])
	must(t, err)
	must(t, f.s.RetentionJob(context.WithoutCancel(ctx)))
	if n := f.count(t, `select count(*) from flutics.app_events`); n != 1 {
		t.Fatalf("events after pruning %d", n)
	}
	if n := f.count(t, `select count(*) from flutics.event_deliveries`); n != 3 {
		t.Fatalf("deliveries after pruning %d", n)
	}
}
