package core

import "testing"

const queryRequireApp = `
manifest: 1
name: Gated
slug: gated
agent: all
tables:
  items:
    columns:
      label: { type: text }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: members_only
    require: sales-ops
    sql: "select label from items"
  - id: open
    sql: "select count(*)::int as n from items"
actions:
  - id: add
    kind: insert_data
    table: items
    args:
      label: {}
`

func TestQueryRequireGroup(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, queryRequireApp)
	must(t, err)
	app := pr.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	carol := f.ident(t, f.carol, f.wsA)
	if _, err := f.s.RunQuery(ctx, app, "members_only", nil, alice); status(err) != 403 {
		t.Fatalf("alice without sales-ops: %v", err)
	}
	if _, err := f.s.RunQuery(ctx, app, "members_only", nil, carol); err != nil {
		t.Fatalf("carol in sales-ops: %v", err)
	}
	if _, err := f.s.RunQuery(ctx, app, "open", nil, alice); err != nil {
		t.Fatalf("open query: %v", err)
	}
}
