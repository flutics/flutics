package core

import (
	"strings"
	"testing"
)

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

const emailRequireApp = `
manifest: 1
name: Gated Mail
slug: gated-mail
tables:
  targets:
    columns:
      email: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: recipients
    require: sales-ops
    sql: select email from targets
actions:
  - id: notify
    kind: transaction
    args:
      email: { type: text, required: true }
    mutations:
      - kind: insert
        table: targets
        args: { email: ":email" }
    after_commit:
      - email:
          to_query: recipients
          per_row: true
          subject: "Hello"
          text: "Hi"
`

func TestQueryRequireAppliesToEmailQuery(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, emailRequireApp)
	must(t, err)
	args := map[string]any{"email": "someone@example.test"}
	_, err = f.s.RunAction(ctx, pr.App.ID, "notify", args, f.ident(t, f.alice, f.wsA), nil)
	if status(err) != 403 || !strings.Contains(err.Error(), "missing required group") {
		t.Fatalf("alice emailed a gated query: %v", err)
	}
	_, err = f.s.RunAction(ctx, pr.App.ID, "notify", args, f.ident(t, f.carol, f.wsA), nil)
	if err != nil && strings.Contains(err.Error(), "missing required group") {
		t.Fatalf("carol in sales-ops: %v", err)
	}
}
