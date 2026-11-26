package core

import "testing"

func TestGuardExportPlanBlocksDropWithImporter(t *testing.T) {
	f := setup(t)
	exporter := `manifest: 1
name: Ex
slug: ex-guard
tables:
  items:
    columns: { title: { type: text } }
exports:
  - name: items_v1
    visibility: protected
    share_with: [app:importer-guard]
    sql: select id from items where deleted_at is null
    columns: { id: uuid }
`
	_, err := f.publish(t, f.wsA, f.owner, exporter)
	must(t, err)
	_, err = f.publish(t, f.wsA, f.builder, `manifest: 1
name: Imp
slug: importer-guard
imports: [ex-guard.items_v1]
queries:
  - id: q
    sql: select id from items_v1
    rate_limit: 10/min
`)
	must(t, err)
	_, err = f.publish(t, f.wsA, f.owner, `manifest: 1
name: Ex
slug: ex-guard
tables:
  items:
    columns: { title: { type: text } }
`)
	if err == nil {
		t.Fatal("expected publish blocked when dropping imported export")
	}
	if status(err) != 422 {
		t.Fatalf("expected 422, got %v", err)
	}
}
