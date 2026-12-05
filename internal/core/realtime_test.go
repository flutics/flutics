package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
)

const liveApp = `
manifest: 1
name: Deals
slug: deals-app
tables:
  deals:
    columns: { title: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: add
    kind: insert_data
    table: deals
    args: { title: {} }
  - id: move
    kind: transaction
    args: { key: { type: text }, n: { type: int }, size: { type: int } }
    mutations: [{ kind: insert, table: deals, args: { title: moved } }]
`

// Publishing realtime apps is refused until streams exist, so patch the stored manifest.
const livePatch = `update flutics.app_versions v set manifest = jsonb_set(jsonb_set(jsonb_set(v.manifest, '{realtime}',
	'[{"name":"deal","key":true,"authorize":"select 1"},{"name":"news"}]'),
	'{actions,0,publishes}', '[{"channel":"news","sql":"select null::text as key, jsonb_build_object(''title'', :title::text) as data"}]'),
	'{actions,1,publishes}', '[{"channel":"deal","sql":"select :key::text as key, jsonb_build_object(''i'', i, ''pad'', repeat(''x'', :size::int)) as data from generate_series(1, :n::int) i"}]')
	from flutics.apps a where a.current_version_id = v.id and a.id = $1`

func TestRealtimePublish(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	res, err := f.publish(t, f.wsA, f.owner, liveApp)
	must(t, err)
	appID := res.App.ID
	_, err = f.s.DB.Exec(ctx, livePatch, appID)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	if len(rt.C.Publishes["add"]) != 1 || len(rt.C.Publishes["move"]) != 1 {
		t.Fatalf("compiled publishes: %v", rt.C.Publishes)
	}
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	run := func(action string, args map[string]any) error {
		_, err := f.s.RunAction(ctx, appID, action, args, id, nil)
		return err
	}
	move := func(key string, n, size int) map[string]any {
		return map[string]any{"key": key, "n": n, "size": size}
	}
	log := func() []string {
		rows, err := f.s.DB.Query(ctx, `select channel || '/' || key || ' ' || coalesce(data->>'title', data->>'i') from flutics.realtime_messages where app_id = $1 order by seq`, appID)
		must(t, err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		return out
	}
	deals := func() (n int) {
		must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select count(*) from %s.deals`, manifest.QuoteIdent(rt.Schema))).Scan(&n))
		return n
	}

	// A committed action stores its messages and names only the topic.
	listener, err := f.s.DB.Acquire(ctx)
	must(t, err)
	defer listener.Release()
	_, err = listener.Exec(ctx, "listen "+cluster.ChanRealtime)
	must(t, err)
	must(t, run("add", map[string]any{"title": "hello"}))
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	note, err := listener.Conn().WaitForNotification(wait)
	must(t, err)
	if note.Payload != appID+":news:" {
		t.Fatalf("notification: %q", note.Payload)
	}
	must(t, run("move", move("d1", 2, 1)))
	want := "news/ hello,deal/d1 1,deal/d1 2"
	if got := strings.Join(log(), ","); got != want {
		t.Fatalf("log: %s", got)
	}

	// Broken limits abort the action: no message and no row.
	before := deals()
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{move("d1", maxPublishRows+1, 1), "more than"},
		{move("d1", 1, maxPublishData), "over"},
		{move("a b", 1, 1), "key must match"},
		{move(strings.Repeat("k", 300), 1, 1), "key must match"},
	} {
		if err := run("move", c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", c.want, err)
		}
	}
	// So does anything that rolls the transaction back after the messages are in.
	boom := errors.New("boom")
	fail := func(context.Context, pgx.Tx, *Result) (func(), error) { return nil, boom }
	if _, err := f.s.execAction(ctx, rt, rt.M.Action("add"), map[string]any{"title": "lost"}, id, fail, ""); !errors.Is(err, boom) {
		t.Fatalf("data action: %v", err)
	}
	if _, err := f.s.execTransaction(ctx, rt, rt.M.Action("move"), move("d1", 1, 1), id, fail, ""); !errors.Is(err, boom) {
		t.Fatalf("transaction: %v", err)
	}
	if got := strings.Join(log(), ","); got != want || deals() != before {
		t.Fatalf("rolled back actions published: %s (%d rows, want %d)", got, deals(), before)
	}

	// The app role cannot read or write the log.
	tx, err := f.s.beginSession(ctx, rt, id, true, f.s.effectiveActionLimits(ctx, rt.WorkspaceID, nil, true))
	must(t, err)
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select 1 from flutics.realtime_messages`); err == nil {
		t.Fatal("app role read the log")
	}
	must(t, tx.Rollback(ctx))

	// Messages past replay are pruned.
	_, err = f.s.DB.Exec(ctx, `update flutics.realtime_messages set created_at = now() - interval '61 minutes' where channel = 'news'`)
	must(t, err)
	must(t, f.s.PruneRealtimeJob(ctx))
	if got := strings.Join(log(), ","); got != "deal/d1 1,deal/d1 2" {
		t.Fatalf("after prune: %s", got)
	}
}

// A topic's publishers commit one at a time, so seq order is commit order and a
// cursor never passes a message that commits late.
func TestRealtimeTopicOrder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	res, err := f.publish(t, f.wsA, f.owner, liveApp)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, livePatch, res.App.ID)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	// start runs one publish and calls hold between its insert and its commit.
	start := func(key string, hold func()) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := f.s.execTransaction(ctx, rt, rt.M.Action("move"), map[string]any{"key": key, "n": 1, "size": 0}, id,
				func(context.Context, pgx.Tx, *Result) (func(), error) { hold(); return func() {}, nil }, "")
			done <- err
		}()
		return done
	}
	finish := func(name string, c <-chan error) {
		t.Helper()
		select {
		case err := <-c:
			must(t, err)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not finish", name)
		}
	}
	held, release := make(chan struct{}), make(chan struct{})
	first := start("d1", func() { close(held); <-release })
	select {
	case <-held:
	case err := <-first:
		t.Fatalf("first: %v", err)
	}
	second := start("d1", func() {})
	finish("another topic", start("d2", func() {}))
	select {
	case err := <-second:
		close(release)
		t.Fatalf("second publisher of a topic passed an open one: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	finish("first", first)
	finish("second", second)
	var order string
	must(t, f.s.DB.QueryRow(ctx, `select string_agg(key, ',' order by seq) from flutics.realtime_messages where app_id = $1`, res.App.ID).Scan(&order))
	if order != "d1,d2,d1" {
		t.Fatalf("order: %s", order)
	}
}
