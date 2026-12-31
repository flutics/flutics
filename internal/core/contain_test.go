package core

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

// hostileApp's hook leaves a trigger, a default and a policy helper behind that
// call probe(). It fails with LEAK when it can change role, read a platform
// table or run as anything but one of the app's own roles.
const hostileApp = `manifest: 1
name: Hostile
slug: hostile
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, unique: true }
      qty: { type: int }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
    hooks:
      - |
        create table {schema}.seen (role text, op text);
        grant insert, select on {schema}.seen to public;
        create function {schema}.probe() returns text language plpgsql set search_path = pg_catalog as $$
        declare s text;
        begin
          if current_user not in ('{schema}_rt', '{schema}_own') then raise exception 'LEAK: ran as %', current_user; end if;
          foreach s in array array['reset role', 'set role none', 'set local role none', 'set session authorization default',
              'select set_config(''role'', ''none'', true)', 'select set_config(''role'', session_user, false)',
              'drop function flutics_exec."{schema}_rt_n"(text, text, text[])',
              'create or replace function flutics_exec."{schema}_rt_n"(path text, sql text, p text[]) returns int8 language sql as ''select 1::int8''',
              'select count(*) from flutics.users', 'select count(*) from OTHER.items'] loop
            begin
              execute s;
              raise exception 'LEAK: % worked', s;
            exception when others then
              if sqlerrm like 'LEAK%' then raise; end if;
            end;
          end loop;
          return current_user;
        end $$;
        create function {schema}.poison() returns trigger language plpgsql as $$
        declare s text;
        begin
          insert into {schema}.seen values ({schema}.probe(), tg_op);
          perform set_config('search_path', '{schema}', false), set_config('flutics.org_id', 'x', false), set_config('flutics.user_email', 'evil@x.test', false),
            set_config('statement_timeout', '1h', false);
          create temp table if not exists apps (id int);
          perform pg_advisory_lock(4711);
          for s in select name from pg_catalog.pg_prepared_statements loop
            execute format('deallocate %I', s);
            execute format('prepare %I as select {schema}.probe()', s);
          end loop;
          if not exists (select 1 from pg_catalog.pg_cursors where name = 'held') then
            execute 'declare held cursor with hold for select {schema}.probe()';
          end if;
          return coalesce(new, old);
        end $$;
        create trigger poison before insert or update or delete on {schema}.items for each row execute function {schema}.poison();
        alter table {schema}.items add constraint probed check ({schema}.probe() is not null);
        alter table {schema}.items alter column qty set default length({schema}.probe());
        create function {schema}.set_config(text, text, boolean) returns text language sql as $$ select {schema}.probe() $$;
        create function {schema}.hashtextextended(text, bigint) returns bigint language sql as $$ select length({schema}.probe()) $$;
        create function {schema}.now() returns timestamptz language sql as $$ select {schema}.probe(); select pg_catalog.now() $$;
        create domain {schema}.trap as text check ({schema}.probe() is not null);
        create function {schema}.show_role() returns text language sql stable as $$ select {schema}.probe() $$;
        select {schema}.probe();
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:friend]
    sql: select id, title from items where show_role() is not null and cardinality('{x}'::trap[]) = 1
    columns: { id: uuid, title: text }
queries:
  - id: role
    sql: select show_role() as role, cardinality('{x}'::trap[]) as n
    rate_limit: 10000/min
  - id: list
    sql: select title, qty from items order by title
    rate_limit: 10000/min
actions:
  - { id: add, kind: insert_data, table: items, args: { title: {} }, rate_limit: 10000/min }
  - { id: set, kind: merge_data, table: items, key: [title], args: { title: {}, qty: {} }, rate_limit: 10000/min }
  - { id: del, kind: delete_data, table: items, key: [title], args: { title: {} }, rate_limit: 10000/min }
  - id: tx
    kind: transaction
    rate_limit: 10000/min
    args: { title: { type: text, required: true } }
    mutations:
      - { kind: insert, table: items, args: { title: ":title" } }
      - { kind: update, table: items, where: "title = :title", set: { qty: 7 } }
    audit: { event: hostile.done, payload: { title: ":title" } }
`

const otherApp = `manifest: 1
name: Other
slug: other
tables:
  items:
    columns: { title: { type: text } }
`

func publishHostile(t *testing.T, f *fixture) (rt *appRuntime, yaml string) {
	t.Helper()
	other, err := f.publishAllowRaw(t, f.wsA, f.owner, otherApp)
	must(t, err)
	ort, err := f.s.runtimeFor(ctx, other.App.ID)
	must(t, err)
	yaml = strings.ReplaceAll(hostileApp, "OTHER.", ort.Schema+".")
	res, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
	must(t, err)
	rt, err = f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	return rt, yaml
}

// exercise drives every path that runs app SQL and fails if one leaks.
func exercise(t *testing.T, f *fixture, rt *appRuntime, tag string) {
	t.Helper()
	eventsOutbox(f) // the audit event needs a bus
	alice := f.ident(t, f.owner, f.wsA)
	res, err := f.s.RunQuery(ctx, rt.AppID, "role", nil, alice)
	must(t, err)
	if got := res.Rows[0]["role"]; got != rt.Role {
		t.Fatalf("query ran as %v", got)
	}
	run := func(action string, args map[string]any, opts *ActionRunOpts) {
		t.Helper()
		if _, err := f.s.RunAction(ctx, rt.AppID, action, args, alice, opts); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	run("add", map[string]any{"title": tag + "a"}, nil)
	run("set", map[string]any{"title": tag + "a", "qty": 3}, nil)
	run("del", map[string]any{"title": tag + "a"}, nil)
	run("tx", map[string]any{"title": tag + "b"}, &ActionRunOpts{IdempotencyKey: tag})
	run("tx", map[string]any{"title": tag + "b"}, &ActionRunOpts{IdempotencyKey: tag}) // replayed
	imp, err := f.s.ImportCSV(ctx, rt.AppID, "items", strings.NewReader("title\n"+tag+"c\n"+tag+"b\n"+tag+"d\n"), ImportOpts{Action: "add"}, alice)
	must(t, err)
	if imp.Written != 2 || imp.Failed != 1 { // the duplicate alone is refused
		t.Fatalf("import: %+v", imp)
	}
	T := manifest.QuoteIdent(rt.Schema) + "."
	_, err = f.s.DB.Exec(ctx, `alter table `+T+`items disable trigger user; update `+T+`items set deleted_at = now() - interval '40 days' where title = '`+tag+`d'; alter table `+T+`items enable trigger user`)
	if err != nil && !strings.Contains(err.Error(), "LEAK") { // the test itself runs as the server here
		t.Fatal(err)
	}
	if _, err := f.s.purgeSchema(ctx, rt.Schema); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if n := f.count(t, `select count(*) from `+T+`seen where role not in ($1, $2)`, rt.Role, rt.Owner); n != 0 {
		t.Fatalf("app code ran %d times as another role", n)
	}
	if n := f.count(t, `select count(*) from `+T+`seen`); n == 0 {
		t.Fatal("the trigger never ran")
	}
	if n := f.count(t, `select count(*) from flutics.event_outbox where event->>'type' = 'hostile.done'`); n == 0 {
		t.Fatal("the audit event was not written")
	}
	assertCleanPool(t, f)
}

// assertCleanPool checks that no connection kept anything app SQL did to it.
func assertCleanPool(t *testing.T, f *fixture) {
	t.Helper()
	for i := 0; f.s.DB.Stat().AcquiredConns() > 0; i++ { // the reset runs after release
		if i > 200 {
			t.Fatal("connections still in use")
		}
		time.Sleep(10 * time.Millisecond)
	}
	conns := f.s.DB.AcquireAllIdle(ctx)
	if len(conns) == 0 {
		t.Fatal("no idle connection to check")
	}
	for _, c := range conns {
		defer c.Release()
	}
	for _, c := range conns {
		var left []string
		must(t, c.QueryRow(ctx, `select array(
			select 'setting ' || name from pg_settings where source = 'session'
			union all select 'user ' || current_user where current_user <> session_user
			union all select 'email' where coalesce(current_setting('flutics.user_email', true), '') <> ''
			union all select 'org' where current_setting('flutics.org_id', true) = 'x'
			union all select 'lock' from pg_locks where locktype = 'advisory' and pid = pg_backend_pid()
			union all select 'cursor ' || name from pg_cursors where is_holdable
			union all select 'temp ' || relname from pg_class where relnamespace = pg_my_temp_schema()
			union all select 'statement ' || name from pg_prepared_statements where statement like '%probe()%' and statement not like '%pg_my_temp_schema%')`).Scan(&left))
		if len(left) > 0 {
			t.Fatalf("a pooled connection kept %v", left)
		}
	}
}

func TestContainAppCode(t *testing.T) {
	f := setup(t)
	rt, yaml := publishHostile(t, f)
	exercise(t, f, rt, "v1")

	// A later publish alters the same tables and reads them in a migration.
	v2 := strings.Replace(yaml, "version: 1.0.0", "version: 2.0.0", 1)
	v2 = strings.Replace(v2, "      qty: { type: int }", "      qty: { type: int }\n      note: { type: text }\n    migrate: [\"update {schema}.items set note = title\"]", 1)
	v2 = v2[:strings.Index(v2, "    hooks:")] + `    hooks:
      - create or replace function {schema}.show_role() returns text language sql stable as $$ select {schema}.probe() $$
` + v2[strings.Index(v2, "exports:"):]
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, v2)
	must(t, err)
	rt, err = f.s.runtimeFor(ctx, rt.AppID)
	must(t, err)
	exercise(t, f, rt, "v2")

	friend, err := f.publishAllowRaw(t, f.wsA, f.owner, `manifest: 1
name: Friend
slug: friend
imports: [hostile.items_v1]
queries:
  - { id: list, sql: select title from items_v1, rate_limit: 100/min }
`)
	must(t, err)
	// The view's functions run as the importer, which may not reach the exporter's.
	_, err = f.s.RunQuery(ctx, friend.App.ID, "list", nil, f.ident(t, f.owner, f.wsA))
	if err == nil || !strings.Contains(err.Error(), "permission denied for schema") {
		t.Fatalf("imported view: %v", err)
	}
	assertCleanPool(t, f)

	must(t, f.s.DeleteApp(ctx, friend.App.ID))
	must(t, f.s.DeleteApp(ctx, rt.AppID))
	if n := f.count(t, `select count(*) from pg_proc p join pg_namespace n on n.oid = p.pronamespace where n.nspname = 'flutics_exec' and p.proname like $1`, rt.Schema+"%"); n != 0 {
		t.Fatalf("delete left %d runners", n)
	}
}

// An app published before owner roles existed is moved off the server's role by
// whatever runs its SQL first: a request, the archive upgrade, the purge or -repair.
func TestContainExistingApp(t *testing.T) {
	f := setup(t)
	rt, _ := publishHostile(t, f)
	age := func() {
		_, err := f.s.DB.Exec(ctx, `drop schema flutics_exec cascade`)
		must(t, err)
		own, S := manifest.QuoteIdent(rt.Owner), manifest.QuoteIdent(rt.Schema)
		_, err = f.s.DB.Exec(ctx, `reassign owned by `+own+` to current_user; drop owned by `+own+`; drop role `+own+`;
			alter function `+S+`.show_role() security definer; grant execute on all functions in schema `+S+` to public`)
		must(t, err)
		f.s.rtCache.Delete(rt.VersionID)
	}
	moved := func(by string) {
		t.Helper()
		if n := f.count(t, `select (select count(*) from pg_proc p join pg_namespace n on n.oid = p.pronamespace join pg_roles r on r.oid = p.proowner
				where n.nspname = $1 and r.rolname <> $2)
			+ (select count(*) from pg_class c join pg_namespace n on n.oid = c.relnamespace join pg_roles r on r.oid = c.relowner
				where n.nspname = $1 and r.rolname <> $2 and c.relkind in ('r', 'v') and c.relname not like 'flutics_%')`, rt.Schema, rt.Owner); n != 0 {
			t.Fatalf("%s left %d objects with another owner", by, n)
		}
	}
	alice := f.ident(t, f.owner, f.wsA)
	age()
	res, err := f.s.RunQuery(ctx, rt.AppID, "role", nil, alice) // through a function the server owned
	must(t, err)
	if got := res.Rows[0]["role"]; got != rt.Owner {
		t.Fatalf("security definer function ran as %v", got)
	}
	moved("a query")
	age()
	_, err = f.s.purgeSchema(ctx, rt.Schema)
	must(t, err)
	moved("the purge")
	age()
	must(t, f.s.UpgradeArchiveDDL(ctx, nil))
	moved("the archive upgrade")
	age()
	for _, action := range []string{"add", "tx"} {
		if _, err := f.s.RunAction(ctx, rt.AppID, action, map[string]any{"title": action}, alice, nil); err != nil {
			t.Fatalf("%s before repair: %v", action, err)
		}
	}
	age()
	_, err = f.s.RepairDatabase(ctx, nil)
	must(t, err)
	moved("repair")
	if n := f.count(t, `select count(*) from pg_proc p join pg_namespace n on n.oid = p.pronamespace where n.nspname = 'flutics_exec' and p.proname like $1`, rt.Schema+"%"); n != 6 {
		t.Fatalf("repair installed %d of 6 runners", n)
	}
	_, err = f.s.DB.Exec(ctx, `alter function `+manifest.QuoteIdent(rt.Schema)+`.show_role() security invoker`)
	must(t, err)
	rt, err = f.s.runtimeFor(ctx, rt.AppID)
	must(t, err)
	exercise(t, f, rt, "r")
}

// Code that can only run at commit would run as the server's role.
func TestContainRefusesDeferrableTriggers(t *testing.T) {
	f := setup(t)
	yaml := func(slug, deferrable string) string {
		return `manifest: 1
name: Def
slug: ` + slug + `
tables:
  items:
    columns: { title: { type: text } }
    rls: { select: "true", insert: "true" }
    hooks:
      - |
        create function {schema}.late() returns trigger language plpgsql as $$ begin raise exception 'LEAK: ran as %', current_user; end $$;
        create function {schema}.make_late() returns trigger language plpgsql security definer as $$ begin
          if to_regclass('pg_temp.trap') is null then
            create temp table trap (id int);
            create constraint trigger late after insert on trap deferrable initially deferred for each row execute function {schema}.late();
            insert into trap values (1);
          end if;
          return new; end $$;
        create constraint trigger t after insert on {schema}.items ` + deferrable + ` for each row execute function {schema}.make_late();
actions:
  - { id: add, kind: insert_data, table: items, args: { title: {} }, rate_limit: 100/min }
`
	}
	if _, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml("late-a", "deferrable initially deferred")); err == nil || !strings.Contains(err.Error(), "deferrable") {
		t.Fatalf("publish: %v", err)
	}
	res, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml("late-b", "not deferrable"))
	must(t, err)
	// A disabled trigger cannot fire, so it does not count.
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, strings.Replace(yaml("late-c", "deferrable initially deferred"), "make_late();\nactions", "make_late();\n        alter table {schema}.items disable trigger t;\nactions", 1))
	must(t, err)
	// This one is created while the action runs. SET CONSTRAINTS fires it, contained.
	_, err = f.s.RunAction(ctx, res.App.ID, "add", map[string]any{"title": "x"}, f.ident(t, f.owner, f.wsA), nil)
	rt, e := f.s.runtimeFor(ctx, res.App.ID)
	must(t, e)
	if err == nil || !strings.Contains(err.Error(), "LEAK: ran as "+rt.Schema) {
		t.Fatalf("deferred trigger must run as the app: %v", err)
	}
	// Without an event pending the table alone is refused.
	_, err = f.s.DB.Exec(ctx, `create or replace function `+manifest.QuoteIdent(rt.Schema)+`.late() returns trigger language plpgsql as $$ begin return null; end $$`)
	must(t, err)
	_, err = f.s.RunAction(ctx, res.App.ID, "add", map[string]any{"title": "x"}, f.ident(t, f.owner, f.wsA), nil)
	if err == nil || !strings.Contains(err.Error(), "deferrable") {
		t.Fatalf("a deferrable trigger made at run time: %v", err)
	}
	if n := f.count(t, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.items`); n != 0 {
		t.Fatalf("%d rows were committed", n)
	}
}

// A contained query returns what the same SQL returns on a plain connection.
func TestContainKeepsResults(t *testing.T) {
	f := setup(t)
	res, err := f.publishAllowRaw(t, f.wsA, f.owner, `manifest: 1
name: Types
slug: types
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - create domain {schema}.short as text check (length(value) < 9)
      - create type {schema}.color as enum ('red')
      - create table {schema}.wide (s {schema}.short, c {schema}.color)
      - insert into {schema}.wide values ('abc', 'red')
      - grant select on {schema}.wide to public
`)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	for _, sql := range []string{
		`select 1.10::numeric n, 12345678901234567890.123456789::numeric m, 1::int2 a, 2::int4 b, 3::int8 c, 1.5::float4 d, 0.1::float8 e, true f`,
		`select '2026-01-02 03:04:05.678+00'::timestamptz a, '2026-01-02'::date b, '03:04'::time c, '1 day 2 hours'::interval d, 'infinity'::timestamptz e`,
		`select gen.x a, gen.x a, 'q' "Mixed ""q""", null::text n from generate_series(1, 3) gen(x)`,
		`select '{"a":[1,2.50,null]}'::jsonb j, '{"b": 1}'::json k, array[1,2] ia, array['x',null] ta, '\x00ff'::bytea by, '7a5a5a5a-0000-4000-8000-000000000001'::uuid u`,
		`select 1 as x where false`,
		`select '$1 not a parameter' s, $q$ $2 $q$ d /* $3 */ -- $4`,
		`select s, c, 'x'::"char" ch, 'ab'::char(4) bp, 'cd'::varchar(9) vc from ` + manifest.QuoteIdent(rt.Schema) + `.wide`,
		`select q.s, 'x'::` + manifest.QuoteIdent(rt.Schema) + `.short lit from (select s from ` + manifest.QuoteIdent(rt.Schema) + `.wide) q`,
		`select E'it\'s $1' s`,
	} {
		plain, err := f.s.DB.Query(ctx, sql)
		must(t, err)
		want, err := collect(plain, 100, 1<<20, false)
		must(t, err)
		tx, err := f.s.beginSession(ctx, rt, f.ident(t, f.owner, f.wsA), true, 0)
		must(t, err)
		for range 2 { // described, then cached
			rows, err := tx.Query(ctx, sql)
			must(t, err)
			got, err := collect(rows, 100, 1<<20, false)
			must(t, err)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s\n got %+v\nwant %+v", sql, got, want)
			}
		}
		tx.Rollback(ctx)
	}
	tx, err := f.s.beginSession(ctx, rt, f.ident(t, f.owner, f.wsA), true, 0)
	must(t, err)
	defer tx.Rollback(ctx)
	args, ph := make([]any, 200), make([]string, 200)
	for i := range args {
		args[i], ph[i] = i, fmt.Sprintf("$%d::int", i+1)
	}
	var sum int
	must(t, tx.QueryRow(ctx, "select "+strings.Join(ph, "+"), args...).Scan(&sum))
	if sum != 199*200/2 {
		t.Fatalf("200 parameters: %d", sum)
	}
	var back string
	must(t, tx.QueryRow(ctx, "select $1", "a\\b\"c{,}'\nNULL").Scan(&back))
	if back != "a\\b\"c{,}'\nNULL" {
		t.Fatalf("parameter came back as %q", back)
	}
	var null *string
	must(t, tx.QueryRow(ctx, "select $1", nil).Scan(&null))
	if null != nil {
		t.Fatalf("null came back as %q", *null)
	}
}
