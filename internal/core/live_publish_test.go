package core

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/flutics/flutics/internal/ratelimit"
)

func (f *fixture) connectCache(t *testing.T, addr string) {
	t.Helper()
	r, err := ratelimit.NewRedis("redis://" + addr)
	must(t, err)
	t.Cleanup(func() { r.Close() })
	f.s.Cache = r.C
}

func TestPublishRefusesWhatIsNotServed(t *testing.T) {
	f := setup(t)
	table := "tables:\n  deals:\n    columns: { title: { type: text } }\n    rls: { select: \"true\", insert: \"true\" }\n"
	action := "actions:\n  - id: add\n    kind: insert_data\n    table: deals\n    args: { title: {} }\n"
	for section, want := range map[string]string{
		"cache:\n  - { name: rates, ttl: 1m }\n": "needs Redis",
		"realtime:\n  - { name: news }\n" + table + action +
			"    publishes: [{ channel: news, sql: \"select null as key, no_such_function() as data\" }]\n": "action add: publish news",
		"realtime:\n  - { name: news, authorize: \"select 1 from deals where no_such_column\" }\n" + table: "channel news: authorize",
	} {
		_, err := f.publish(t, f.wsA, f.owner, "manifest: 1\nname: Live\nslug: live-app\n"+section)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", section, err)
		}
	}
}

const cachedApp = `
manifest: 1
name: Rates
slug: rates-app
cache:
  - { name: mine, ttl: 1m }
  - { name: team, ttl: 1m, shared: true }
tables:
  rates:
    columns: { pair: { type: text, required: true }, value: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: set_rate
    kind: insert_data
    table: rates
    args: { pair: {}, value: { optional: true } }
    caches:
      - { namespace: team, sql: "select :pair::text as key, :value::text as value" }
      - { namespace: mine, sql: "select 'last' as key, jsonb_build_object('pair', :pair::text) as value" }
  - id: set_then_delete
    kind: transaction
    mutations: [{ kind: insert, table: rates, args: { pair: gone } }]
    caches:
      - { namespace: team, sql: "select 'gone' as key, 'new' as value" }
      - { namespace: team, sql: "select 'gone' as key, null::text as value" }
  - id: bulk
    kind: transaction
    args: { n: { type: int }, size: { type: int } }
    mutations: [{ kind: insert, table: rates, args: { pair: bulk } }]
    caches:
      - { namespace: team, sql: "select 'k' || i as key, repeat('x', :size::int) as value from generate_series(1, :n::int) i" }
`

func TestCacheWrites(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	f.connectCache(t, mr.Addr())
	res, err := f.publish(t, f.wsA, f.owner, cachedApp)
	must(t, err)
	appID := res.App.ID
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, appID).Scan(&schema))
	id, err := f.s.LoadIdentity(ctx, f.owner.ID, f.wsA.ID)
	must(t, err)
	run := func(action string, args map[string]any) error {
		_, err := f.s.RunAction(ctx, appID, action, args, id, nil)
		return err
	}
	get := func(ns, key string) string {
		v, err := f.s.CacheGet(ctx, appID, f.owner.ID, ns, key)
		must(t, err)
		return string(v)
	}

	must(t, run("set_rate", map[string]any{"pair": "EURUSD", "value": "1.1"}))
	if v := get("team", "EURUSD"); v != `"1.1"` {
		t.Fatalf("shared value: %q", v)
	}
	if v := get("mine", "last"); v != `{"pair": "EURUSD"}` {
		t.Fatalf("own value: %q", v)
	}
	must(t, run("set_rate", map[string]any{"pair": "EURUSD"})) // null deletes
	if v := get("team", "EURUSD"); v != "" {
		t.Fatalf("after delete: %q", v)
	}

	// Without a user (a system delivery) only shared namespaces are written.
	rt, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	entries, err := f.s.cacheRows(ctx, tx, rt, rt.M.Action("set_rate"), map[string]string{"pair": "A", "value": "1"}, &Identity{Kind: "internal"})
	must(t, err)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].key, ":team:s:A") {
		t.Fatalf("no-user entries: %v", entries)
	}
	// Anonymous and external callers delete but never store.
	for _, kind := range []string{"anonymous", "external"} {
		who := &Identity{Kind: kind, UserID: f.owner.ID}
		entries, err = f.s.cacheRows(ctx, tx, rt, rt.M.Action("set_rate"), map[string]string{"pair": "A", "value": "1"}, who)
		must(t, err)
		if len(entries) != 0 {
			t.Fatalf("%s stored %v", kind, entries)
		}
		entries, err = f.s.cacheRows(ctx, tx, rt, rt.M.Action("set_rate"), map[string]string{"pair": "A"}, who)
		must(t, err)
		if len(entries) != 1 || entries[0].value != "" {
			t.Fatalf("%s delete: %v", kind, entries)
		}
	}
	must(t, tx.Rollback(ctx))

	// The last row for a key wins, so a later delete is not undone.
	must(t, run("set_then_delete", nil))
	if v := get("team", "gone"); v != "" {
		t.Fatalf("delete after write: %q", v)
	}

	// A rolled back action writes nothing.
	for want, args := range map[string]map[string]any{
		"more than 50 entries": {"n": 51, "size": 1},
		"value is over":        {"n": 1, "size": maxCacheValue},
	} {
		if err := run("bulk", args); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
	if err := run("set_rate", map[string]any{"pair": "bad key", "value": "1"}); err == nil || !strings.Contains(err.Error(), "key must match") {
		t.Fatalf("invalid key: %v", err)
	}
	if v := get("team", "k1"); v != "" {
		t.Fatalf("failed action wrote %q", v)
	}
	var stored int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+schema+`.rates where pair in ('bad key', 'bulk')`).Scan(&stored))
	if stored != 0 {
		t.Fatalf("failed actions committed %d rows", stored)
	}

	// The per-app entry limit: new keys are dropped, existing ones still update.
	must(t, run("bulk", map[string]any{"n": maxCacheRows, "size": 1}))
	for j := range maxCacheEntries {
		_, err := mr.ZAdd(indexKey(mr), float64(time.Now().Add(time.Hour).UnixMilli()), fmt.Sprintf("filler%d", j))
		must(t, err)
	}
	must(t, run("bulk", map[string]any{"n": maxCacheRows, "size": 2})) // existing keys
	must(t, run("set_rate", map[string]any{"pair": "NEW", "value": "2"}))
	if v := get("team", "NEW"); v != "" {
		t.Fatalf("entry over the limit stored: %q", v)
	}
	if v := get("team", "k1"); v != `"xx"` {
		t.Fatalf("existing entry: %q", v)
	}

	// An outage does not fail the action.
	hung, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer hung.Close()
	f.connectCache(t, hung.Addr().String())
	start := time.Now()
	must(t, run("set_rate", map[string]any{"pair": "GBPUSD", "value": "3"}))
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("action during outage took %s", d)
	}
}

func indexKey(mr *miniredis.Miniredis) string {
	for _, k := range mr.Keys() {
		if strings.HasSuffix(k, ":ci") {
			return k
		}
	}
	return ""
}

const ownApp = `
manifest: 1
name: Own
slug: own-app
cache:
  - { name: mine, ttl: 1m }
tables:
  notes:
    columns: { body: { type: text }, owner_id: { type: user, default: $user_id } }
    rls: { select: "owner_id = current_user_id()", insert: "owner_id = current_user_id()" }
actions:
  - id: add
    kind: insert_data
    table: notes
    args: { body: {} }
    caches:
      - { namespace: mine, sql: "select 'all' as key, string_agg(body, ',' order by body) as value from notes" }
`

// The cache select runs under the caller's RLS and lands in the caller's entry.
func TestCacheWritesRespectRLS(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.connectCache(t, miniredis.RunT(t).Addr())
	_, err := f.publish(t, f.wsA, f.owner, strings.Replace(ownApp, "from notes", "from notes where nope", 1))
	if err == nil || !strings.Contains(err.Error(), "action add: cache mine") {
		t.Fatalf("bad column: %v", err)
	}
	res, err := f.publish(t, f.wsA, f.owner, ownApp)
	must(t, err)
	for _, c := range []struct {
		u    *User
		body string
	}{{f.alice, "a"}, {f.bob, "b"}} {
		_, err := f.s.RunAction(ctx, res.App.ID, "add", map[string]any{"body": c.body}, f.ident(t, c.u, f.wsA), nil)
		must(t, err)
	}
	for u, want := range map[*User]string{f.alice: `"a"`, f.bob: `"b"`, f.carol: ""} {
		v, err := f.s.CacheGet(ctx, res.App.ID, u.ID, "mine", "all")
		must(t, err)
		if string(v) != want {
			t.Fatalf("%s: %q, want %q", u.Email, v, want)
		}
	}
}
