package core

import (
	"fmt"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

func grantCellMigratorNoInherit(t *testing.T, f *fixture, schema string) {
	t.Helper()
	rt, own := schema+"_rt", schema+"_own"
	_, err := f.s.DB.Exec(ctx, `grant "`+rt+`" to current_user with inherit false`)
	must(t, err)
	var pg16 bool
	must(t, f.s.DB.QueryRow(ctx, `select current_setting('server_version_num')::int >= 160000`).Scan(&pg16))
	if pg16 {
		_, err = f.s.DB.Exec(ctx, `grant "`+own+`" to current_user with inherit true, set true`)
	} else {
		_, err = f.s.DB.Exec(ctx, `grant "`+own+`" to current_user`)
	}
	must(t, err)
}

func tableOwner(t *testing.T, f *fixture, schema, table string) string {
	t.Helper()
	var owner string
	must(t, f.s.DB.QueryRow(ctx, `select r.rolname from pg_class c join pg_namespace n on n.oid = c.relnamespace
		join pg_roles r on r.oid = c.relowner where n.nspname = $1 and c.relname = $2`, schema, table).Scan(&owner))
	return owner
}

func TestAppOwnerHookCreatesOwnedObjects(t *testing.T) {
	f := setup(t)
	slug := "own-hook-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yaml := fmt.Sprintf(`manifest: 1
name: Own Hook
slug: %s
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - |
        create table {schema}.audit (id serial primary key, note text);
        create or replace function {schema}.stamp() returns trigger language plpgsql security definer as $$ begin new.note := 'x'; return new; end $$;
        create trigger t before insert on {schema}.audit for each row execute function {schema}.stamp();
`, slug)
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where slug = $1`, slug).Scan(&schema))
	want := schema + "_own"
	if tableOwner(t, f, schema, "items") != want || tableOwner(t, f, schema, "audit") != want {
		t.Fatalf("tables not owned by %s", want)
	}
	var fnOwner string
	must(t, f.s.DB.QueryRow(ctx, `select r.rolname from pg_proc p join pg_namespace n on n.oid = p.pronamespace join pg_roles r on r.oid = p.proowner
		where n.nspname = $1 and p.proname = 'stamp'`, schema).Scan(&fnOwner))
	if fnOwner != want {
		t.Fatalf("function owner %s", fnOwner)
	}
	var left bool
	must(t, f.s.DB.QueryRow(ctx, `select to_regprocedure($1) is not null`, schema+".flutics_apply(text)").Scan(&left))
	if left {
		t.Fatal("flutics_apply left behind")
	}
}

func TestAppOwnerHookRejectsEscalation(t *testing.T) {
	f := setup(t)
	other, err := f.publishAllowRaw(t, f.wsA, f.owner, `manifest: 1
name: Other
slug: own-other
tables:
  items:
    columns: { title: { type: text } }
`)
	must(t, err)
	var otherSchema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, other.App.ID).Scan(&otherSchema))
	cases := []struct {
		name, hook, want string
	}{
		{"other_app", `select 1 from ` + otherSchema + `.items limit 1`, "permission denied for schema " + otherSchema},
		{"set_role", `set role none`, `cannot set parameter "role"`},
		{"platform_users", `select 1 from flutics.users limit 1`, "permission denied for schema flutics"},
		{"flutics_rt_fn", `create function flutics_rt.own_leak_%s() returns int language sql as $$ select 1 $$`, "permission denied for schema flutics_rt"},
		{"reset_role", `do $x$ begin perform set_config('role', current_user, true); reset role; end $x$`, `cannot set parameter "role"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			slug := "own-bad-" + strings.ReplaceAll(c.name, "_", "-")
			hook := strings.ReplaceAll(c.hook, "%s", strings.ReplaceAll(slug, "-", "_"))
			yaml := fmt.Sprintf(`manifest: 1
name: Bad
slug: %s
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - %q
`, slug, hook)
			_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error with %q, got %v", c.want, err)
			}
			var schema string
			if e := f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where slug = $1`, slug).Scan(&schema); e == nil {
				var left bool
				must(t, f.s.DB.QueryRow(ctx, `select to_regprocedure($1) is not null`, schema+".flutics_apply(text)").Scan(&left))
				if left {
					t.Fatal("flutics_apply left behind")
				}
			}
		})
	}
}

func TestAppOwnerRenameMigrateIsContained(t *testing.T) {
	f := setup(t)
	yaml := func(version, table, extra string) string {
		return `manifest: 1
name: Ren
slug: own-ren
version: ` + version + `
tables:
  ` + table + `:
` + extra + `    columns: { title: { type: text } }
`
	}
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml("1.0.0", "items", ""))
	must(t, err)
	migrate := func(sql string) string {
		return "    rename_from: items\n    migrate: [" + fmt.Sprintf("%q", sql) + "]\n"
	}
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, yaml("2.0.0", "things", migrate("reset role")))
	if err == nil || !strings.Contains(err.Error(), `cannot set parameter "role"`) {
		t.Fatalf("migrate on a renamed table: %v", err)
	}
	res, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml("2.0.0", "things", migrate("create index things_title on things (title)")))
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, res.App.ID).Scan(&schema))
	if got := tableOwner(t, f, schema, "things"); got != schema+"_own" {
		t.Fatalf("renamed table owner %s", got)
	}
}

// The app's role owns the runner while hooks execute: one that redefines it must
// not change the role the next hook runs as.
func TestAppOwnerRunnerIsRecreatedPerHook(t *testing.T) {
	f := setup(t)
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, `manifest: 1
name: Runner
slug: own-runner
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - create or replace function {schema}.flutics_apply(sql text) returns void language plpgsql security invoker as $$ begin execute sql; end $$
      - create table {schema}.second as select current_user::text as role
`)
	must(t, err)
	var schema, role string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where slug = 'own-runner'`).Scan(&schema))
	must(t, f.s.DB.QueryRow(ctx, "select role from "+manifest.QuoteIdent(schema)+".second").Scan(&role))
	if role != schema+"_own" {
		t.Fatalf("second hook ran as %q", role)
	}
}

func TestAppOwnerDeferredConstraintRunsAsOwner(t *testing.T) {
	f := setup(t)
	slug := "own-def-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yaml := fmt.Sprintf(`manifest: 1
name: Def
slug: %s
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - |
        create table {schema}.def_log (role text);
        create function {schema}.def_trg() returns trigger language plpgsql as $$
        begin insert into {schema}.def_log values (current_user); return NEW; end $$;
        create table {schema}.parents (id int primary key);
        create table {schema}.children (id int references {schema}.parents(id) deferrable initially deferred);
        create constraint trigger children_def after insert on {schema}.children deferrable initially deferred for each row execute function {schema}.def_trg();
        insert into {schema}.parents values (1);
        insert into {schema}.children values (1);
`, slug)
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where slug = $1`, slug).Scan(&schema))
	var role string
	must(t, f.s.DB.QueryRow(ctx, fmt.Sprintf(`select role from %s.def_log limit 1`, manifest.QuoteIdent(schema))).Scan(&role))
	if role != schema+"_own" {
		t.Fatalf("deferred check saw %q", role)
	}
}

func TestAppOwnerUpgradeAndRepair(t *testing.T) {
	f := setup(t)
	slug := "own-up-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`manifest: 1
name: Up
slug: %s
tables:
  items:
    columns: { title: { type: text } }
queries:
  - id: list
    sql: select id::text, title from items
    rate_limit: 100/min
`, slug)
	res, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, res.App.ID).Scan(&schema))
	srv, own := "", schema+"_own"
	must(t, f.s.DB.QueryRow(ctx, `select current_user`).Scan(&srv))
	for _, rel := range []string{"items"} {
		_, err := f.s.DB.Exec(ctx, fmt.Sprintf(`alter table %s.%s owner to %s`, manifest.QuoteIdent(schema), manifest.QuoteIdent(rel), manifest.QuoteIdent(srv)))
		must(t, err)
	}
	_, err = f.s.DB.Exec(ctx, `create type `+manifest.QuoteIdent(schema)+`.state as enum ('a')`) // left by an old hook
	must(t, err)
	v2 := fmt.Sprintf(`manifest: 1
name: Up
slug: %s
version: 2.0.0
tables:
  items:
    columns:
      title: { type: text }
      note: { type: text }
queries:
  - id: list
    sql: select id::text, title from items
    rate_limit: 100/min
`, slug)
	_, err = f.publish(t, f.wsA, f.owner, v2)
	must(t, err)
	if tableOwner(t, f, schema, "items") != own {
		t.Fatalf("republish did not restore owner")
	}
	var typeOwner string
	must(t, f.s.DB.QueryRow(ctx, `select typowner::regrole::text from pg_type where oid = to_regtype($1)`, schema+".state").Scan(&typeOwner))
	if typeOwner != own {
		t.Fatalf("enum owner %s", typeOwner)
	}
	for _, sql := range []string{
		`reassign owned by ` + manifest.QuoteIdent(own) + ` to ` + manifest.QuoteIdent(srv),
		`drop owned by ` + manifest.QuoteIdent(own),
		`revoke ` + manifest.QuoteIdent(own) + ` from ` + manifest.QuoteIdent(srv),
		`drop role ` + manifest.QuoteIdent(own),
	} {
		_, err = f.s.DB.Exec(ctx, sql)
		must(t, err)
	}
	must(t, f.s.UpgradeArchiveDDL(ctx, nil)) // server start before the app has an owner role
	if got := tableOwner(t, f, schema, "items"); got != srv {
		t.Fatalf("startup changed the owner to %s", got)
	}
	n, err := f.s.RepairDatabase(ctx, nil)
	must(t, err)
	if n < 1 {
		t.Fatalf("repair %d", n)
	}
	if tableOwner(t, f, schema, "items") != own {
		t.Fatal("repair did not restore owner")
	}
	alice := f.ident(t, f.owner, f.wsA)
	if _, err := f.s.RunQuery(ctx, res.App.ID, "list", nil, alice); err != nil {
		t.Fatalf("query: %v", err)
	}
}

func TestAppOwnerNoInheritLifecycle(t *testing.T) {
	f := setup(t)
	slug := "own-ni-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	base := fmt.Sprintf(`manifest: 1
name: NI
slug: %s
tables:
  items:
    columns: { title: { type: text } }
    rls:
      select: "true"
      insert: "true"
actions:
  - id: add
    kind: insert_data
    table: items
    args: { title: {} }
    rate_limit: 10000/min
queries:
  - id: list
    sql: select title from items
    rate_limit: 100/min
`, slug)
	res, err := f.publish(t, f.wsA, f.owner, base)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, res.App.ID).Scan(&schema))
	grantCellMigratorNoInherit(t, f, schema)
	v2 := fmt.Sprintf(`manifest: 1
name: NI
slug: %s
version: 2.0.0
tables:
  items:
    columns:
      title: { type: text }
      extra: { type: text }
    rls:
      select: "true"
      insert: "true"
actions:
  - id: add
    kind: insert_data
    table: items
    args: { title: {} }
    rate_limit: 10000/min
queries:
  - id: list
    sql: select title from items
    rate_limit: 100/min
`, slug)
	_, err = f.publish(t, f.wsA, f.owner, v2)
	must(t, err)
	_, err = f.s.RunAction(ctx, res.App.ID, "add", map[string]any{"title": "a"}, f.ident(t, f.owner, f.wsA), nil)
	must(t, err)
	must(t, f.s.DeleteApp(ctx, res.App.ID))
	for _, role := range []string{schema + "_rt", schema + "_own"} {
		var ok bool
		must(t, f.s.DB.QueryRow(ctx, `select exists(select 1 from pg_roles where rolname = $1)`, role).Scan(&ok))
		if ok {
			t.Fatalf("role %s still exists", role)
		}
	}
}

func TestAppOwnerImportViewInHook(t *testing.T) {
	f := setup(t)
	ex := `manifest: 1
name: Ex Own
slug: ex-own
tables:
  items:
    columns: { title: { type: text } }
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:imp-own]
    sql: select id, title from items where deleted_at is null
    columns: { id: uuid, title: text }
`
	imp := `manifest: 1
name: Imp Own
slug: imp-own
imports: [ex-own.items_v1]
tables:
  log:
    columns: { note: { type: text } }
    hooks:
      - "create table {schema}.snap as select * from items_v1"
queries:
  - id: q
    sql: select 1::int as n
    rate_limit: 10/min
`
	_, err := f.publish(t, f.wsA, f.owner, ex)
	must(t, err)
	res, err := f.publishAllowRaw(t, f.wsA, f.owner, imp)
	must(t, err)
	alice := f.ident(t, f.owner, f.wsA)
	if _, err := f.s.RunQuery(ctx, res.App.ID, "q", nil, alice); err != nil {
		t.Fatalf("approved import read: %v", err)
	}
	pend := strings.Replace(imp, "imp-own", "imp-pend", 1)
	pend = strings.Replace(pend, "Imp Own", "Imp Pend", 1)
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(pend), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: f.perms(t, f.builder, f.wsA), Trigger: "test",
		MarketplaceVerified: true, AllowRawSQL: true,
	})
	if err == nil || !strings.Contains(err.Error(), `"items_v1" does not exist`) {
		t.Fatalf("pending import publish: %v", err)
	}
	var impSchema, exSchema string
	must(t, f.s.DB.QueryRow(ctx, `select i.schema_name, e.schema_name from flutics.apps i, flutics.apps e where i.slug = 'imp-own' and e.slug = 'ex-own'`).Scan(&impSchema, &exSchema))
	canRead := func(role string) (ok bool) {
		must(t, f.s.DB.QueryRow(ctx, `select has_table_privilege($1, $2, 'select')`, impSchema+role, "exports_"+exSchema+".items_v1").Scan(&ok))
		return ok
	}
	if !canRead("_own") || !canRead("_rt") {
		t.Fatal("import not granted")
	}
	dropped := strings.Replace(strings.Replace(imp, "imports: [ex-own.items_v1]\n", "version: 9.0.0\n", 1), "create table {schema}.snap as select * from items_v1", "select 1", 1)
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, dropped)
	must(t, err)
	if canRead("_own") || canRead("_rt") {
		t.Fatal("dropped import is still readable")
	}
}

func TestAppOwnerDropsStrayFluticsRTFunc(t *testing.T) {
	f := setup(t)
	slug := "own-rt-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`manifest: 1
name: RT
slug: %s
tables:
  items:
    columns: { title: { type: text } }
`, slug)
	_, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where slug = $1`, slug).Scan(&schema))
	keep := "flutics_rt.keep_global_" + strings.ReplaceAll(slug, "-", "_")
	stray := "flutics_rt.stray_" + strings.ReplaceAll(slug, "-", "_")
	for _, sql := range []string{
		fmt.Sprintf(`create function %s() returns int language sql as $$ select 1 $$`, keep),
		fmt.Sprintf(`create function %s() returns int language sql as $$ select 1 from %s.items limit 1 $$`, stray, manifest.QuoteIdent(schema)),
	} {
		_, err := f.s.DB.Exec(ctx, sql)
		must(t, err)
	}
	v2 := strings.Replace(v1, "manifest: 1", "manifest: 1\nversion: 2.0.0", 1)
	_, err = f.publish(t, f.wsA, f.owner, v2)
	must(t, err)
	var strayLeft, keepLeft bool
	must(t, f.s.DB.QueryRow(ctx, `select to_regprocedure($1) is not null`, stray+"()").Scan(&strayLeft))
	must(t, f.s.DB.QueryRow(ctx, `select to_regprocedure($1) is not null`, keep+"()").Scan(&keepLeft))
	if strayLeft || !keepLeft {
		t.Fatalf("stray=%v keep=%v", strayLeft, keepLeft)
	}
}
