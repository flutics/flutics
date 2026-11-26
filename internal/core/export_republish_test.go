package core

import (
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
			ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Force: force})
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

func TestForcedExportChangesWithoutImporters(t *testing.T) {
	f := setup(t)
	y := func(qty, cols, sel string) []byte {
		return []byte(`manifest: 1
name: Solo
slug: solo-re
tables:
  items:
    columns: { title: { type: text }, qty: { type: ` + qty + ` } }
exports:
  - name: items_v1
    sql: select ` + sel + ` from items where deleted_at is null
    columns: { ` + cols + ` }
`)
	}
	for _, m := range [][]byte{
		y("int", "id: uuid, qty: number", "id, qty"),
		y("bigint", "id: uuid, qty: number", "id, qty"), // retype under an unchanged export
		y("bigint", "id: uuid", "id"),                   // incompatible contract
	} {
		_, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: m, Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Force: true})
		must(t, err)
	}
}
