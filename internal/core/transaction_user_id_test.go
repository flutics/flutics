package core

import "testing"

const decideApp = `
manifest: 1
name: Decide
slug: decide
tables:
  decisions:
    columns:
      note: { type: text }
      decided_by: { type: user }
    rls:
      select: "true"
      insert: "true"
      update: "true"
queries:
  - id: one
    sql: "select decided_by::text as decided_by from decisions where note = :note"
    args:
      note: { type: text }
actions:
  - id: decide
    kind: transaction
    args:
      note: { type: text, required: true }
    mutations:
      - kind: insert
        table: decisions
        args:
          note: ":note"
          decided_by: $user_id
  - id: redecide
    kind: transaction
    args:
      note: { type: text, required: true }
    mutations:
      - kind: update
        table: decisions
        where: "note = :note"
        set:
          decided_by: $user_id
`

func TestTransactionMutationUserID(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, decideApp)
	must(t, err)
	app := pr.App.ID
	bob := f.ident(t, f.bob, f.wsA)
	if _, err := f.s.RunAction(ctx, app, "decide", map[string]any{"note": "x"}, bob, nil); err != nil {
		t.Fatalf("decide: %v", err)
	}
	q, err := f.s.RunQuery(ctx, app, "one", map[string]any{"note": "x"}, bob)
	must(t, err)
	if q.Rows[0]["decided_by"] != f.bob.ID {
		t.Fatalf("decided_by = %v want bob %s", q.Rows[0]["decided_by"], f.bob.ID)
	}
	if _, err := f.s.RunAction(ctx, app, "redecide", map[string]any{"note": "x"}, f.ident(t, f.alice, f.wsA), nil); err != nil {
		t.Fatalf("redecide: %v", err)
	}
	q, err = f.s.RunQuery(ctx, app, "one", map[string]any{"note": "x"}, bob)
	must(t, err)
	if q.Rows[0]["decided_by"] != f.alice.ID {
		t.Fatalf("after update decided_by = %v want alice %s", q.Rows[0]["decided_by"], f.alice.ID)
	}
	if p := mutationParam("$user_id", "", AnonymousIdentity()); p != nil {
		t.Fatalf("anonymous $user_id = %#v, want NULL", p)
	}
	if p := mutationParam(":note", "", AnonymousIdentity()); p != "" {
		t.Fatalf("empty argument = %#v, want an empty string", p)
	}
}
