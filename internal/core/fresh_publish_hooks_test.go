package core

import "testing"

// Fresh publish must run table hooks before export views when the app has no imports.
func TestFreshPublishHookBeforeExportView(t *testing.T) {
	f := setup(t)
	yaml := `manifest: 1
name: Hooked
slug: hook-fresh
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - "create function {schema}.up(v text) returns text language sql immutable as 'select upper(v)'"
exports:
  - name: items_v1
    sql: select id, up(title) as title from items where deleted_at is null
    columns: { id: uuid, title: text }
`
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
	must(t, err)
	var found bool
	must(t, f.s.DB.QueryRow(ctx, `select exists(select 1 from pg_views v join flutics.apps a on v.schemaname = 'exports_' || a.schema_name
		where a.slug = 'hook-fresh' and v.viewname = 'items_v1')`).Scan(&found))
	if !found {
		t.Fatal("export view missing after fresh publish")
	}
}
