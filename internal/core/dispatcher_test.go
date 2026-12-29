package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const ledgerApp = `
manifest: 1
name: Ledger
slug: ledger
tables:
  entries:
    columns:
      ref: { type: text }
      line: { type: text }
      client_ref: { type: uuid } # not unique, so the test sees a repeated call
    rls:
      select: "true"
      insert: "flutics_rt.has_group('finance')"
  switches:
    columns: { name: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: open_line_v1
    kind: insert_data
    table: entries
    args: { ref: {}, line: {}, client_ref: { type: uuid } }
  - id: close_v1
    kind: transaction
    require: finance
    args: { ref: { type: text, required: true } }
    assertions:
      - id: ready
        sql: "select exists(select 1 from switches where name = 'ready')"
        error: { code: NOT_READY, message: "not ready" }
    mutations:
      - kind: insert
        table: entries
        args: { ref: ":ref", line: closed }
  - id: flip
    kind: insert_data
    table: switches
    args: { name: {} }
exports:
  - { name: open_line_v1, kind: action, share_with: [app:shop] }
  - { name: close_v1, kind: action, share_with: [app:shop] }
subscribes:
  - on: shop.order_confirmed.v1
    action: open_line_v1
    for_each: lines
    only: produced
    groups: [finance]
    args:
      ref: "{{data.ref}}"
      line: "{{item.line_id}}"
      client_ref: "{{uuid:event.id,item.line_id}}"
  - on: shop.order_created.v1
    action: close_v1
    groups: [finance]
    args: { ref: "{{data.ref}}" }
`

type ledger struct {
	*fixture
	shop, app, schema string
}

func setupLedger(t *testing.T) *ledger {
	t.Helper()
	f := setup(t)
	l := &ledger{fixture: f}
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	l.shop = r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, ledgerApp)
	must(t, err)
	l.app = r.App.ID
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, l.app).Scan(&l.schema))
	return l
}

func (l *ledger) dispatch(t *testing.T) int {
	t.Helper()
	n, err := l.s.DispatchDeliveries(ctx)
	must(t, err)
	return n
}

// due makes every waiting delivery due now.
func (l *ledger) due(t *testing.T) {
	t.Helper()
	_, err := l.s.DB.Exec(ctx, `update flutics.event_deliveries set next_attempt_at = now() where status = 'retrying'`)
	must(t, err)
}

// flip lets close_v1's assertion pass.
func (l *ledger) flip(t *testing.T) {
	t.Helper()
	_, err := l.s.RunAction(ctx, l.app, "flip", map[string]any{"name": "ready"}, l.ident(t, l.owner, l.wsA), nil)
	must(t, err)
}

func (l *ledger) entries(t *testing.T) int {
	t.Helper()
	return l.count(t, `select count(*) from `+l.schema+`.entries`)
}

type state struct {
	Status, Error string
	Attempts      int
	Dedup         bool
}

func (l *ledger) delivery(t *testing.T, action, ref string) (s state) {
	t.Helper()
	must(t, l.s.DB.QueryRow(ctx, `select d.status, coalesce(d.last_error,''), d.attempts, d.deduplicated
		from flutics.event_deliveries d join flutics.app_events e on e.id = d.event_id
		join flutics.event_subscriptions s on s.id = d.subscription_id
		where s.action = $1 and e.data->>'ref' = $2`, action, ref).Scan(&s.Status, &s.Error, &s.Attempts, &s.Dedup))
	return s
}

func TestDeliveryFansOutAndAppliesOnce(t *testing.T) {
	l := setupLedger(t)
	id := l.newOrder(t, l.shop, "SO-1")
	_, err := l.s.DB.Exec(ctx, `update flutics.event_subscriptions set enabled = false where action = 'close_v1'`)
	must(t, err)
	_, err = l.s.RunAction(ctx, l.shop, "confirm", map[string]any{"order_id": id}, l.ident(t, l.owner, l.wsA), nil)
	must(t, err)
	// The paused subscription keeps its delivery, and later events of the same
	// order wait behind it in that consumer.
	if n := l.dispatch(t); n != 0 {
		t.Fatalf("ran past a paused delivery: %d", n)
	}
	l.flip(t)
	_, err = l.s.DB.Exec(ctx, `update flutics.event_subscriptions set enabled = true`)
	must(t, err)
	if n := l.dispatch(t); n != 2 {
		t.Fatalf("delivered %d", n)
	}
	if s := l.delivery(t, "open_line_v1", "SO-1"); s.Status != "done" || s.Attempts != 1 {
		t.Fatalf("%+v", s)
	}
	if n := l.entries(t); n != 3 { // closed, plus the produced lines a and c
		t.Fatalf("entries %d", n)
	}
	// A worker that died after call "0" (line a) committed: the reclaim skips it
	// and runs only the rest.
	_, err = l.s.DB.Exec(ctx, `update flutics.event_deliveries set status = 'running', applied = '{0}', locked_until = now() - interval '1 second'
		where correlation_id <> '' and consumer_app_id = $1 and cardinality(applied) = 2`, l.app)
	must(t, err)
	l.dispatch(t)
	if s := l.delivery(t, "open_line_v1", "SO-1"); s.Status != "done" || s.Attempts != 2 {
		t.Fatalf("reclaimed %+v", s)
	}
	lines := `select count(*) from ` + l.schema + `.entries where line = $1`
	if a, c := l.count(t, lines, "a"), l.count(t, lines, "c"); a != 1 || c != 2 {
		t.Fatalf("after reclaim: a=%d c=%d", a, c)
	}
	// A live lease is left alone, and a stale attempt cannot mark anything.
	_, err = l.s.DB.Exec(ctx, `update flutics.event_deliveries set status = 'running', locked_until = now() + interval '1 minute' where cardinality(applied) = 2`)
	must(t, err)
	if n := l.dispatch(t); n != 0 {
		t.Fatalf("claimed a leased delivery: %d", n)
	}
	var did string
	must(t, l.s.DB.QueryRow(ctx, `select id from flutics.event_deliveries where status = 'running'`).Scan(&did))
	if err := markApplied(ctx, l.s.DB, &delivery{ID: did, Attempts: 1}, "9"); err == nil {
		t.Fatal("stale attempt marked a call")
	}
}

func TestDeliveryRetriesDeadLettersAndKeepsOrder(t *testing.T) {
	l := setupLedger(t)
	l.newOrder(t, l.shop, "SO-1")
	l.newOrder(t, l.shop, "SO-2")
	// A second event for SO-1's correlation id waits behind the failing first one.
	_, err := l.s.DB.Exec(ctx, `update flutics.app_events set correlation_id = (select correlation_id from flutics.app_events where data->>'ref' = 'SO-1')
		where data->>'ref' = 'SO-2'`)
	must(t, err)
	_, err = l.s.DB.Exec(ctx, `update flutics.event_deliveries set correlation_id = (select correlation_id from flutics.app_events where data->>'ref' = 'SO-1')`)
	must(t, err)
	l.dispatch(t)
	s := l.delivery(t, "close_v1", "SO-1")
	if s.Status != "retrying" || s.Attempts != 1 || !strings.Contains(s.Error, "not ready") {
		t.Fatalf("%+v", s)
	}
	if s := l.delivery(t, "close_v1", "SO-2"); s.Attempts != 0 {
		t.Fatalf("ran out of order %+v", s)
	}
	if n := l.dispatch(t); n != 0 {
		t.Fatalf("ignored the backoff: %d", n)
	}
	for range maxDeliveryAttempts - 1 {
		l.due(t)
		l.dispatch(t)
	}
	if s := l.delivery(t, "close_v1", "SO-1"); s.Status != "dead" || s.Attempts != maxDeliveryAttempts {
		t.Fatalf("%+v", s)
	}
	// Dead is never retried by itself and no longer blocks the next event.
	l.flip(t)
	l.due(t)
	l.dispatch(t)
	if s := l.delivery(t, "close_v1", "SO-2"); s.Status != "done" {
		t.Fatalf("%+v", s)
	}
	if s := l.delivery(t, "close_v1", "SO-1"); s.Status != "dead" || s.Attempts != maxDeliveryAttempts {
		t.Fatalf("%+v", s)
	}
	if n := l.entries(t); n != 1 {
		t.Fatalf("entries %d", n)
	}
	must(t, l.s.observeDeliveries(ctx))
}

func TestDeliveryCountsDuplicateAsApplied(t *testing.T) {
	f := setup(t)
	dup := strings.Replace(ledgerApp, `error: { code: NOT_READY, message: "not ready" }`, `error: { code: DUPLICATE, message: "already there" }`, 1)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, dup)
	must(t, err)
	l := &ledger{fixture: f, app: r.App.ID, shop: shop}
	f.newOrder(t, shop, "SO-1")
	l.dispatch(t)
	if s := l.delivery(t, "close_v1", "SO-1"); s.Status != "done" || !s.Dedup {
		t.Fatalf("%+v", s)
	}
}

func TestDeliveryDepthLimit(t *testing.T) {
	l := setupLedger(t)
	deep := context.WithValue(ctx, eventDepthKey{}, maxEventDepth+1)
	_, err := l.s.RunAction(deep, l.shop, "create_order", map[string]any{"ref": "SO-1"}, l.ident(t, l.owner, l.wsA), nil)
	if status(err) != 422 {
		t.Fatalf("err %v", err)
	}
}

func TestDeliveryAuthorization(t *testing.T) {
	l := setupLedger(t)
	// Only someone holding the group (or workspaces:update) may publish it.
	_, err := l.publish(t, l.wsA, l.builder, strings.Replace(ledgerApp, "slug: ledger", "slug: ledger2", 1))
	if status(err) != 403 {
		t.Fatalf("builder published a finance subscription: %v", err)
	}
	// Revoking the share stops delivery; RLS applies when the group is dropped.
	_, err = l.publish(t, l.wsA, l.owner, strings.Replace(ledgerApp, "close_v1, kind: action, share_with: [app:shop]", "close_v1, kind: action, share_with: [app:other]", 1))
	must(t, err)
	l.newOrder(t, l.shop, "SO-1")
	l.dispatch(t)
	if s := l.delivery(t, "close_v1", "SO-1"); s.Status != "retrying" || !strings.Contains(s.Error, "not shared") {
		t.Fatalf("%+v", s)
	}
	noGroups := strings.Replace(ledgerApp, "    groups: [finance]\n    args:\n      ref:", "    args:\n      ref:", 1)
	_, err = l.publish(t, l.wsA, l.owner, noGroups)
	must(t, err)
	l.flip(t)
	id := l.newOrder(t, l.shop, "SO-2")
	_, err = l.s.RunAction(ctx, l.shop, "confirm", map[string]any{"order_id": id}, l.ident(t, l.owner, l.wsA), nil)
	must(t, err)
	l.dispatch(t)
	if s := l.delivery(t, "open_line_v1", "SO-2"); s.Status != "retrying" {
		t.Fatalf("inserted without the group %+v", s)
	}
	if n := l.entries(t); n != 1 { // only SO-2's "closed" row
		t.Fatalf("entries %d", n)
	}
	// A delivery that is running while its subscription is removed parks when it
	// fails, keeping its claim until then.
	_, err = l.s.DB.Exec(ctx, `update flutics.event_deliveries set next_attempt_at = now() where status = 'retrying'`)
	must(t, err)
	running, err := l.s.claimDelivery(ctx)
	must(t, err)
	// A removed subscription goes inactive.
	_, err = l.publish(t, l.wsA, l.owner, ledgerApp[:strings.Index(ledgerApp, "subscribes:")])
	must(t, err)
	if n := l.count(t, `select count(*) from flutics.event_subscriptions where active`); n != 0 {
		t.Fatalf("active subscriptions %d", n)
	}
	running.Action = "missing"
	running.Spec = []byte(`{"action":"missing"}`)
	must(t, l.s.runDelivery(ctx, running))
	if n := l.count(t, `select count(*) from flutics.event_deliveries where id = $1 and status = 'parked'`, running.ID); n != 1 {
		t.Fatal("a failed run of a removed subscription was not parked")
	}
	parked := l.count(t, `select count(*) from flutics.event_deliveries where status = 'parked'`)
	if parked == 0 || l.count(t, `select count(*) from flutics.event_deliveries where status in ('pending','retrying')`) != 0 {
		t.Fatalf("removed subscriptions left deliveries queued (parked %d)", parked)
	}
	// Declaring them again puts the deliveries back.
	_, err = l.publish(t, l.wsA, l.owner, ledgerApp)
	must(t, err)
	if n := l.count(t, `select count(*) from flutics.event_deliveries where status = 'pending'`); n != parked {
		t.Fatalf("requeued %d of %d", n, parked)
	}
}

const hookApp = `
manifest: 1
name: Hook
slug: hook
actions:
  - id: notify_v1
    kind: call_webhook
    args: { ref: { type: text } }
    request:
      url: HOOK_URL
      method: POST
      body: { ref: "{{args.ref}}" }
exports:
  - { name: notify_v1, kind: action, share_with: [app:shop] }
subscribes:
  - on: shop.order_created.v1
    action: notify_v1
    args: { ref: "{{data.ref}}" }
`

func TestDeliveryToWebhookRetriesOnErrorStatus(t *testing.T) {
	f := setup(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
		}
	}))
	t.Cleanup(srv.Close)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, strings.Replace(hookApp, "HOOK_URL", srv.URL, 1))
	must(t, err)
	l := &ledger{fixture: f, app: r.App.ID}
	f.newOrder(t, shop, "SO-1")
	l.dispatch(t)
	if s := l.delivery(t, "notify_v1", "SO-1"); s.Status != "retrying" || !strings.Contains(s.Error, "503") {
		t.Fatalf("%+v", s)
	}
	l.due(t)
	l.dispatch(t)
	if s := l.delivery(t, "notify_v1", "SO-1"); s.Status != "done" || calls.Load() != 2 {
		t.Fatalf("%+v calls %d", s, calls.Load())
	}
}

// numbersApps move values a float64 cannot hold from an event into a row.
const numbersSource = `
manifest: 1
name: Source
slug: source
tables:
  seeds:
    columns: { ref: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: emit
    kind: insert_data
    table: seeds
    args: { ref: {} }
    emits:
      - type: source.seeded.v1
        schema:
          - { name: big, type: bigint, required: true }
          - { name: amount, type: number }
        sql: "select jsonb_build_object('big', 9007199254740993::bigint, 'amount', 12345678901234567.89::numeric, 'pad', repeat('x', 4000)) as data"
`

const numbersSink = `
manifest: 1
name: Sink
slug: sink
tables:
  nums:
    columns: { big: { type: bigint }, amount: { type: number }, label: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: store_v1
    kind: insert_data
    table: nums
    args: { big: {}, amount: {}, label: {} }
exports:
  - { name: store_v1, kind: action, share_with: [app:source] }
subscribes:
  - on: source.seeded.v1
    action: store_v1
    args: { big: "{{data.big}}", amount: "{{data.amount}}", label: "n{{data.big}}" }
`

func TestDeliveryKeepsLargeNumbersAndBoundsPayloads(t *testing.T) {
	f := setup(t)
	r, err := f.publish(t, f.wsA, f.owner, numbersSource)
	must(t, err)
	source := r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, numbersSink)
	must(t, err)
	l := &ledger{fixture: f, app: r.App.ID}
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, l.app).Scan(&schema))
	owner := f.ident(t, f.owner, f.wsA)
	_, err = f.s.RunAction(ctx, source, "emit", map[string]any{"ref": "a"}, owner, nil)
	must(t, err)
	l.dispatch(t)
	var big, amount, label string
	must(t, f.s.DB.QueryRow(ctx, `select big::text, amount::text, label from `+schema+`.nums`).Scan(&big, &amount, &label))
	if big != "9007199254740993" || amount != "12345678901234567.89" || label != "n9007199254740993" {
		t.Fatalf("big=%s amount=%s label=%s", big, amount, label)
	}
	f.s.Cfg.MaxResultBytes = 2000
	if _, err = f.s.RunAction(ctx, source, "emit", map[string]any{"ref": "b"}, owner, nil); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized event: %v", err)
	}
}

func TestDeliveryInterruptedByShutdownKeepsTheAttempt(t *testing.T) {
	f := setup(t)
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // lets the server notice the client leaving
		cancel()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	shop := r.App.ID
	r, err = f.publish(t, f.wsA, f.owner, strings.Replace(hookApp, "HOOK_URL", srv.URL, 1))
	must(t, err)
	l := &ledger{fixture: f, app: r.App.ID}
	f.newOrder(t, shop, "SO-1")
	_, err = f.s.DB.Exec(ctx, `update flutics.event_deliveries set attempts = $1, status = 'retrying'`, maxDeliveryAttempts-1)
	must(t, err)
	d, err := f.s.claimDelivery(ctx)
	must(t, err)
	must(t, f.s.runDelivery(run, d))
	if s := l.delivery(t, "notify_v1", "SO-1"); s.Status != "retrying" || s.Attempts != maxDeliveryAttempts-1 {
		t.Fatalf("%+v", s)
	}
}

func TestDeliveryStaysInItsWorkspace(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsB, f.owner, shopApp)
	must(t, err)
	_, err = f.publish(t, f.wsB, f.owner, ledgerApp)
	must(t, err)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	f.newOrder(t, r.App.ID, "SO-1")
	if n := f.count(t, `select count(*) from flutics.event_deliveries`); n != 0 {
		t.Fatalf("another workspace got %d deliveries", n)
	}
}

func TestDeliveryConcurrentDispatchersKeepOrder(t *testing.T) {
	l := setupLedger(t)
	l.flip(t)
	const orders = 8
	for i := range orders {
		id := l.newOrder(t, l.shop, fmt.Sprintf("SO-%d", i))
		_, err := l.s.RunAction(ctx, l.shop, "confirm", map[string]any{"order_id": id}, l.ident(t, l.owner, l.wsA), nil)
		must(t, err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.s.DispatchDeliveries(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	l.dispatch(t)
	if n := l.entries(t); n != 3*orders {
		t.Fatalf("entries %d", n)
	}
	// The create event's row committed before the confirm event's rows.
	bad := l.count(t, `select count(*) from `+l.schema+`.entries a join `+l.schema+`.entries b on a.ref = b.ref
		where a.line = 'closed' and b.line <> 'closed' and a.created_at > b.created_at`)
	if bad != 0 {
		t.Fatalf("%d rows out of order", bad)
	}
}

func TestDeliveryInCellModeScopesByOrg(t *testing.T) {
	l := setupLedger(t)
	l.flip(t)
	l.newOrder(t, l.shop, "SO-1")
	cfg := l.s.DB.Config().Copy()
	db.OrgIsolation(cfg, true)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	t.Cleanup(pool.Close)
	admin := l.s.DB
	_, err = admin.Exec(ctx, `insert into flutics.orgs(slug, name, status) values ('other', 'Other', 'active')`)
	must(t, err)
	l.s.DB, l.s.Cfg.Cell.Mode = pool, true
	t.Cleanup(func() { l.s.DB = admin })
	// Without an org the rows are invisible, so the dispatcher must scope itself.
	if d, err := l.s.claimDelivery(org.WithSystem(ctx)); err != nil || d != nil {
		t.Fatalf("claimed without an org: %+v %v", d, err)
	}
	if n := l.dispatch(t); n != 1 {
		t.Fatalf("delivered %d", n)
	}
}

func TestEmitHoldsPublisherOrderUntilCommit(t *testing.T) {
	f := setup(t)
	r, err := f.publish(t, f.wsA, f.owner, shopApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, r.App.ID)
	must(t, err)
	emit := func(ctx context.Context, corr string) (pgx.Tx, error) {
		tx, err := f.s.DB.Begin(ctx)
		must(t, err)
		t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(ctx)) })
		return tx, insertEvent(ctx, tx, rt, "shop.order_created.v1", emittedRow{CorrelationID: &corr, Data: []byte(`{}`)}, 0, "")
	}
	first, err := emit(ctx, "a")
	must(t, err)
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := emit(short, "b"); err == nil {
		t.Fatal("a second ordered emit did not wait for the first to commit")
	}
	must(t, first.Commit(ctx))
	_, err = emit(ctx, "b")
	must(t, err)
}
