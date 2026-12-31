package core

import (
	"fmt"
	"strings"
	"testing"
)

// An importer view created by a hook depends on the exporter's export view, so
// the exporter must be republishable without dropping that view.
func TestRepublishExportWithDependentImporter(t *testing.T) {
	f := setup(t)
	ex := func(qty, extra, where string) string {
		return `manifest: 1
name: Ex
slug: ex-re
tables:
  items:
    columns: { title: { type: text }, qty: { type: ` + qty + ` }` + extra + ` }
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:imp-re]
    sql: select id, qty from items where deleted_at is null` + where + `
    columns: { id: uuid, qty: number }
`
	}
	imp := `manifest: 1
name: Imp
slug: imp-re
imports: [ex-re.items_v1]
tables:
  settings:
    columns: { note: { type: text } }
    hooks:
      - "create or replace view {schema}.seen as select id from items_v1"
queries:
  - id: q
    sql: select id from items_v1
    rate_limit: 10/min
`
	pub := func(y string, force bool) error {
		_, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(y), Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Force: force, AllowRawSQL: true})
		return err
	}
	v1 := ex("int", "", "")
	must(t, pub(v1, false))
	must(t, pub(imp, false))
	for range 2 {
		must(t, pub(v1, false))
		must(t, pub(imp, false))
	}
	// Compatible definition change and additive column keep the view in place.
	must(t, pub(ex("int", ", extra: { type: int }", " and qty > 0"), false))
	// Dropping a column of the exported table recreates the view, which the
	// dependent importer view forbids.
	err := pub(ex("int", "", " and qty > 0"), true)
	if err == nil || status(err) != 422 || !strings.Contains(err.Error(), "imp-re") {
		t.Fatalf("want 422 naming importer, got %v", err)
	}
	must(t, pub(imp, false))
}

// A hook that cascades an unchanged export view away must not leave it missing.
func TestRepublishRestoresViewDroppedByHook(t *testing.T) {
	f := setup(t)
	base := `manifest: 1
name: Hooked
slug: hooked-re
tables:
  items:
    columns: { title: { type: text } }
`
	full := base + `    hooks:
      - "drop function if exists {schema}.up(text) cascade"
      - "create function {schema}.up(v text) returns text language sql immutable as 'select upper(v)'"
exports:
  - name: items_v1
    sql: select id, up(title) as title from items where deleted_at is null
    columns: { id: uuid, title: text }
`
	for _, y := range []string{base, full, full} {
		_, err := f.publishAllowRaw(t, f.wsA, f.owner, y)
		must(t, err)
	}
	var found bool
	must(t, f.s.DB.QueryRow(ctx, `select exists(select 1 from pg_views v join flutics.apps a on v.schemaname = 'exports_' || a.schema_name
		where a.slug = 'hooked-re' and v.viewname = 'items_v1')`).Scan(&found))
	if !found {
		t.Fatal("export view missing after republish")
	}
}

// A CASCADE in an exporter hook must not silently remove an importer's view,
// and a plain drop/create of a function an export uses must keep working.
func TestRepublishHooksAroundExportViews(t *testing.T) {
	f := setup(t)
	ex := func(slug, cascade string) string {
		return `manifest: 1
name: Fn
slug: ` + slug + `
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - "drop function if exists {schema}.up(text) ` + cascade + `"
      - "create function {schema}.up(v text) returns text language sql immutable as 'select upper(v)'"
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:imp-fn]
    sql: select id, up(title) as title from items where deleted_at is null
    columns: { id: uuid, title: text }
`
	}
	base := func(slug string) string {
		return "manifest: 1\nname: Fn\nslug: " + slug + "\ntables:\n  items:\n    columns: { title: { type: text } }\n"
	}
	pub := func(y string) error {
		_, err := f.publishAllowRaw(t, f.wsA, f.owner, y)
		return err
	}
	// No dependents: republishing works although the export view uses the function.
	for _, y := range []string{base("solo-fn"), ex("solo-fn", ""), ex("solo-fn", "")} {
		must(t, pub(y))
	}
	must(t, pub(base("ex-fn")))
	must(t, pub(ex("ex-fn", "cascade")))
	must(t, pub(`manifest: 1
name: Imp
slug: imp-fn
imports: [ex-fn.items_v1]
tables:
  settings:
    columns: { note: { type: text } }
    hooks:
      - "create or replace view {schema}.seen as select id from items_v1"
`))
	err := pub(ex("ex-fn", "cascade"))
	if err == nil || status(err) != 422 || !strings.Contains(err.Error(), "imp-fn") {
		t.Fatalf("want 422 naming importer, got %v", err)
	}
	var found bool
	must(t, f.s.DB.QueryRow(ctx, `select exists(select 1 from pg_views where viewname = 'seen')`).Scan(&found))
	if !found {
		t.Fatal("importer view was dropped")
	}
}

// Export views survive republishes, so unsharing must revoke old grants,
// including from an app that stopped importing the export.
func TestRepublishRevokesUnsharedExport(t *testing.T) {
	f := setup(t)
	ex := func(shareB string) string {
		e := func(n, share string) string {
			return "  - name: " + n + "\n    visibility: protected\n    share_with: [" + share + "]\n    sql: select id from items where deleted_at is null\n    columns: { id: uuid }\n"
		}
		return "manifest: 1\nname: Ex\nslug: ex-rv\ntables:\n  items:\n    columns: { title: { type: text } }\nexports:\n" + e("a_v1", "app:imp-rv") + e("b_v1", shareB)
	}
	imp := func(imports string) string {
		return "manifest: 1\nname: Imp\nslug: imp-rv\nimports: [" + imports + "]\nqueries:\n  - id: q\n    sql: select id from a_v1\n    rate_limit: 10/min\n"
	}
	pub := func(y string) {
		t.Helper()
		_, err := f.publish(t, f.wsA, f.owner, y)
		must(t, err)
	}
	can := func(view string) bool {
		t.Helper()
		var ok bool
		must(t, f.s.DB.QueryRow(ctx, `select has_table_privilege(i.schema_name || '_rt', 'exports_' || e.schema_name || '.' || $1, 'select')
			from flutics.apps e, flutics.apps i where e.slug = 'ex-rv' and i.slug = 'imp-rv'`, view).Scan(&ok))
		return ok
	}
	pub(ex("app:imp-rv"))
	pub(imp("ex-rv.a_v1, ex-rv.b_v1"))
	pub(imp("ex-rv.a_v1"))
	pub(ex(""))
	if !can("a_v1") || can("b_v1") {
		t.Fatalf("a_v1=%v b_v1=%v, want true false", can("a_v1"), can("b_v1"))
	}
}

// The migrator reads imports for every importer's hook views, so a pending
// importer must not take that grant away from an approved one.
func TestPendingImporterKeepsMigratorGrant(t *testing.T) {
	f := setup(t)
	ex := `manifest: 1
name: Ex
slug: ex-mg
tables:
  items:
    columns: { title: { type: text } }
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:ok-mg]
    sql: select id from items where deleted_at is null
    columns: { id: uuid }
`
	imp := func(slug, hook string) string {
		return "manifest: 1\nname: " + slug + "\nslug: " + slug + "\nimports: [ex-mg.items_v1]\n" + hook + "\nqueries:\n  - id: q\n    sql: select id from items_v1\n    rate_limit: 10/min\n"
	}
	hook := `tables:
  scratch:
    columns: { note: { type: text } }
    hooks:
      - "create table {schema}.copy as select * from items_v1"`
	_, err := f.publish(t, f.wsA, f.owner, ex)
	must(t, err)
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, imp("ok-mg", hook))
	must(t, err)
	_, err = f.publish(t, f.wsA, f.builder, imp("pending-mg", ""))
	must(t, err)
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(imp("pending-mg", hook)), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: f.perms(t, f.builder, f.wsA), Trigger: "test", MarketplaceVerified: true, AllowRawSQL: true})
	if err == nil || !strings.Contains(err.Error(), `"items_v1" does not exist`) { // no USAGE on the export schema
		t.Fatalf("pending importer hook read export: %v", err)
	}
	// A changed hook runs during the migration, before imports are synced.
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, imp("ok-mg", strings.Replace(hook, "}.copy", "}.copy2", 1)))
	must(t, err)
}

// A cell migrator is a member of app roles without inheriting them: it must
// still replace an export view, and a pending importer's hooks must not read
// through the grant held for approved importers.
func TestNonInheritingMigrator(t *testing.T) {
	f := setup(t)
	ex := func(where string) string {
		return `manifest: 1
name: Ex
slug: ex-ni
tables:
  items:
    columns: { title: { type: text } }
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:ok-ni]
    sql: select id from items where deleted_at is null` + where + `
    columns: { id: uuid }
`
	}
	imp := func(slug, extra string) string {
		return "manifest: 1\nname: " + slug + "\nslug: " + slug + "\nimports: [ex-ni.items_v1]\n" + extra
	}
	hook := func(table string) string {
		return "tables:\n  settings:\n    columns: { note: { type: text } }\n    hooks:\n      - \"create table if not exists {schema}." + table + " as select * from items_v1\"\n"
	}
	_, err := f.publish(t, f.wsA, f.owner, ex(""))
	must(t, err)
	noInherit := func(slug string) {
		var role string
		must(t, f.s.DB.QueryRow(ctx, `select schema_name || '_rt' from flutics.apps where slug = $1`, slug).Scan(&role))
		_, err := f.s.DB.Exec(ctx, `grant "`+role+`" to current_user with inherit false`)
		must(t, err)
	}
	noInherit("ex-ni")
	_, err = f.publish(t, f.wsA, f.owner, ex(" and title is not null"))
	must(t, err)
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, imp("ok-ni", hook("copy")))
	must(t, err)
	noInherit("ok-ni") // it holds SELECT on the export too
	_, err = f.publish(t, f.wsA, f.builder, imp("pending-ni", hook("stolen")))
	if err == nil || status(err) != 403 || !strings.Contains(err.Error(), "raw SQL at publish") {
		t.Fatalf("builder must not publish importer hooks: %v", err)
	}
	// Past the gate, a pending importer's hook still cannot read the export.
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(imp("pending-ni", hook("stolen"))), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: f.perms(t, f.builder, f.wsA), Trigger: "test", MarketplaceVerified: true})
	if err == nil || !strings.Contains(err.Error(), `"items_v1" does not exist`) { // no USAGE on the export schema
		t.Fatalf("pending importer hook read the export: %v", err)
	}
	_, err = f.publish(t, f.wsA, f.builder, imp("pending-ni", ""))
	must(t, err)
	// The approved importer's hooks still work afterwards.
	_, err = f.publishAllowRaw(t, f.wsA, f.owner, imp("ok-ni", hook("again")))
	must(t, err)
}

// Installs published before importers got schema USAGE are fixed by -repair.
func TestRepairRestoresImportAccess(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithExport)
	must(t, err)
	res, err := f.publish(t, f.wsA, f.owner, billingImporter)
	must(t, err)
	var xs, imR string
	must(t, f.s.DB.QueryRow(ctx, `select 'exports_' || e.schema_name, a.schema_name || '_rt'
		from flutics.app_imports i join flutics.apps a on a.id = i.importer_app_id join flutics.apps e on e.id = i.exporter_app_id
		where a.id = $1`, res.App.ID).Scan(&xs, &imR))
	for _, sql := range []string{
		fmt.Sprintf(`revoke usage on schema %q from %q`, xs, imR),
		fmt.Sprintf(`revoke all on all tables in schema %q from %q`, xs, imR),
	} {
		_, err := f.s.DB.Exec(ctx, sql)
		must(t, err)
	}
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunQuery(ctx, res.App.ID, "q", nil, alice); err == nil {
		t.Fatal("expected query to fail without import grants")
	}
	_, err = f.s.RepairDatabase(ctx, nil)
	must(t, err)
	_, err = f.s.RunQuery(ctx, res.App.ID, "q", nil, alice)
	must(t, err)
}
