package core

import (
	"fmt"
	"strings"
	"testing"
)

const contactsApp = `
manifest: 1
name: Contacts
slug: contacts
tables:
  contacts:
    columns:
      email: { type: text, required: true, unique: true }
      name: { type: text }
      age: { type: int, min: 0, max: 150 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "true"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id()"
actions:
  - id: add_contact
    kind: insert_data
    table: contacts
    require: sales
    args:
      email: { type: text, max_length: 60 }
      name: { type: text, optional: true }
      age: { type: int, min: 0, max: 150, optional: true }
      owner_id: { type: user, optional: true }
    rate_limit: 1000/min
  - id: sync_contact
    kind: merge_data
    upsert: true
    table: contacts
    key: [email]
    args:
      email: { type: text }
      name: { type: text, optional: true }
      age: { type: int, min: 0, max: 150, optional: true }
    rate_limit: 1000/min
queries:
  - id: all
    sql: select email, name, age, owner_id from contacts order by email
    rate_limit: 1000/min
`

func importCount(t *testing.T, f *fixture, app string, id *Identity) int {
	t.Helper()
	r, err := f.s.RunQuery(ctx, app, "all", nil, id)
	must(t, err)
	return r.RowCount
}

func TestImportCSV(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, contactsApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	alice.Groups, bob.Groups = []string{"sales"}, []string{"sales"}

	csv := "\ufeffE-mail,Name,age,ignored\n" +
		"a@x.test,Ann,30,z\n" +
		"b@x.test,Bob,abc,z\n" + // bad int
		"c@x.test,Cy,200,z\n" + // check constraint
		"d@x.test,Di\n" + // short row
		"e@x.test,Eve,41,z\n"
	o := ImportOpts{Mapping: map[string]string{"E-mail": "email", "Name": "name"}}

	o.DryRun = true
	r, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(csv), o, alice)
	must(t, err)
	if r.Rows != 5 || r.Written != 2 || r.Failed != 3 || len(r.Errors) != 3 || r.Errors[0].Row != 2 || r.Unmapped[0] != "ignored" || len(r.Headers) != 4 || r.Columns[0] != "email" || len(r.Columns) != 4 {
		t.Fatalf("dry run: %+v", r)
	}
	if n := importCount(t, f, app, alice); n != 0 {
		t.Fatalf("dry run wrote %d rows", n)
	}

	o.DryRun = false
	r, err = f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(csv), o, alice)
	must(t, err)
	if r.Written != 2 || r.Failed != 3 {
		t.Fatalf("import: %+v", r)
	}
	if n := importCount(t, f, app, alice); n != 2 {
		t.Fatalf("want 2 rows, got %d", n)
	}

	// Without a key a re-import fails on the unique column instead of duplicating.
	r, err = f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(csv), o, alice)
	must(t, err)
	if r.Written != 0 || r.Failed != 5 {
		t.Fatalf("re-import without key: %+v", r)
	}

	// With a key it is idempotent and updates in place.
	o.Key = "email"
	upd := "email,name\na@x.test,Ann Updated\nf@x.test,Fay\n"
	for i := 0; i < 2; i++ {
		r, err = f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(upd), o, alice)
		must(t, err)
		if r.Failed != 0 || r.Written != 2 {
			t.Fatalf("upsert run %d: %+v", i, r)
		}
	}
	q, err := f.s.RunQuery(ctx, app, "all", nil, alice)
	must(t, err)
	if q.RowCount != 3 || q.Rows[0]["name"] != "Ann Updated" || q.Rows[0]["age"] == nil {
		t.Fatalf("after upsert: %+v", q.Rows)
	}

	// RLS: Bob cannot overwrite Alice's row, nor insert a row owned by Alice.
	r, err = f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("email,name\na@x.test,Hijack\ng@x.test,Gus\n"), o, bob)
	must(t, err)
	if r.Written != 1 || r.Failed != 1 || !strings.Contains(r.Errors[0].Error, "row-level security") {
		t.Fatalf("bob upsert over alice's row: %+v", r)
	}
	r, err = f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("email,owner_id\nh@x.test,"+f.alice.ID+"\n"), ImportOpts{}, bob)
	must(t, err)
	if r.Written != 0 || r.Failed != 1 || !strings.Contains(r.Errors[0].Error, "row-level security") {
		t.Fatalf("bob insert as alice: %+v", r)
	}
	if q, _ = f.s.RunQuery(ctx, app, "all", nil, bob); q.Rows[0]["name"] != "Ann Updated" {
		t.Fatalf("alice's row changed: %+v", q.Rows[0])
	}
}

func TestImportCSVRejects(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, contactsApp)
	must(t, err)
	app := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	alice.Groups = []string{"sales"}
	ext := *alice
	ext.Kind = "external"
	cases := []struct {
		name string
		csv  string
		o    ImportOpts
		id   *Identity
		want int
	}{
		{"external user", "email\na@x.test\n", ImportOpts{}, &ext, 403},
		{"empty file", "", ImportOpts{}, alice, 400},
		{"no matching header", "foo\n1\n", ImportOpts{}, alice, 400},
		{"unknown mapped column", "x\n1\n", ImportOpts{Mapping: map[string]string{"x": "nope"}}, alice, 400},
		{"required column unmapped", "name\nAnn\n", ImportOpts{}, alice, 400},
		{"key not unique", "email,name\na@x.test,A\n", ImportOpts{Key: "name"}, alice, 400},
		{"key not mapped", "email\na@x.test\n", ImportOpts{Key: "id"}, alice, 400},
		{"column mapped twice", "email,E\na,b\n", ImportOpts{Mapping: map[string]string{"E": "email"}}, alice, 400},
	}
	for _, c := range cases {
		if _, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(c.csv), c.o, c.id); status(err) != c.want {
			t.Errorf("%s: want %d, got %v", c.name, c.want, err)
		}
	}
	if _, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("email\na@x.test\n"), ImportOpts{Agent: true}, alice); status(err) != 403 {
		t.Errorf("agent import into an app without agent: all: %v", err)
	}
	r, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("Mail,Who\na@x.test,A\n"), ImportOpts{DryRun: true}, alice)
	if err != nil || r.Problem == "" || len(r.Headers) != 2 || len(r.Columns) != 4 {
		t.Errorf("dry run with unusable mapping should report it with headers: %+v %v", r, err)
	}
	if _, err := f.s.ImportCSV(ctx, app, "missing", strings.NewReader("a\n1\n"), ImportOpts{}, alice); status(err) != 404 {
		t.Errorf("unknown table: %v", err)
	}
}

// Import runs rows through the declared action: its require group, argument
// validation and shape rules hold, and it is refused where they cannot.
func TestImportCSVAction(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, contactsApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	alice.Groups = []string{"sales"} // bob is not in the action's require: group
	csv := "email,name\na@x.test,Ann\n"

	if _, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(csv), ImportOpts{}, bob); status(err) != 403 {
		t.Fatalf("non-member of require: group: %v", err)
	}
	if n := importCount(t, f, app, bob); n != 0 {
		t.Fatalf("rejected import wrote %d rows", n)
	}

	// Argument validation matches a normal call: add_contact caps email at 60 chars.
	long := strings.Repeat("x", 61) + "@x.test"
	r, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("email\n"+long+"\nok@x.test\n"), ImportOpts{}, alice)
	must(t, err)
	if r.Written != 1 || r.Failed != 1 || !strings.Contains(r.Errors[0].Error, "max length") {
		t.Fatalf("validation parity: %+v", r)
	}
	_, err = f.s.RunAction(ctx, app, "add_contact", map[string]any{"email": long}, alice, nil)
	if status(err) != 400 {
		t.Fatalf("a normal call rejects it too: %v", err)
	}

	// A column that is not an argument of the action cannot be imported.
	if _, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader("email,id\na@x.test,"+f.alice.ID+"\n"), ImportOpts{Mapping: map[string]string{"id": "id"}}, alice); status(err) != 400 {
		t.Fatalf("non-argument column: %v", err)
	}
	// Unknown or non-matching actions are refused.
	for _, o := range []ImportOpts{{Action: "nope"}, {Action: "sync_contact"}, {Action: "add_contact", Key: "email"}} {
		if _, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(csv), o, alice); status(err) == 200 {
			t.Fatalf("%+v: want an error", o)
		}
	}

	// No suitable action, or one with steps a batch cannot run per row: refused.
	for name, m := range map[string]string{
		"no action":  strings.Replace(contactsApp, "kind: insert_data\n    table: contacts", "kind: merge_data\n    key: [email]\n    table: contacts", 1),
		"assertions": strings.Replace(contactsApp, "    require: sales\n", "    require: sales\n    assertions:\n      - id: a\n        sql: \"select true\"\n        error: { code: NOPE, message: no }\n", 1),
	} {
		res, err := f.publish(t, f.wsA, f.owner, strings.Replace(m, "slug: contacts", "slug: contacts-"+strings.ReplaceAll(name, " ", "-"), 1))
		must(t, err)
		if _, err := f.s.ImportCSV(ctx, res.App.ID, "contacts", strings.NewReader(csv), ImportOpts{}, alice); status(err) != 400 {
			t.Errorf("%s: want 400, got %v", name, err)
		}
	}
}

func TestImportCSVLarge(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, contactsApp)
	must(t, err)
	app := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	alice.Groups = []string{"sales"}
	const n = 5000
	bad := 0
	var b strings.Builder
	b.WriteString("email,name,age\n")
	for i := 0; i < n; i++ {
		age := "30"
		if i%33 == 0 {
			bad++
			age = "x" // bad rows spread over several batches
		}
		fmt.Fprintf(&b, "u%d@x.test,\"User, %d\",%s\n", i, i, age)
	}
	run := func(dry bool) *ImportResult {
		r, err := f.s.ImportCSV(ctx, app, "contacts", strings.NewReader(b.String()), ImportOpts{DryRun: dry, Key: "email"}, alice)
		must(t, err)
		return r
	}
	for _, dry := range []bool{true, false} {
		r := run(dry)
		if r.Rows != n || r.Failed != bad || r.Written != n-bad || len(r.Errors) != importMaxErrors {
			t.Fatalf("dry=%v: rows=%d written=%d failed=%d errors=%d first=%v", dry, r.Rows, r.Written, r.Failed, len(r.Errors), r.Errors[:3])
		}
	}
	if got := importCount(t, f, app, alice); got != n-bad {
		t.Fatalf("want %d rows, got %d", n-bad, got)
	}
	if r := run(false); r.Written != n-bad || importCount(t, f, app, alice) != n-bad {
		t.Fatalf("second run not idempotent: %+v", r)
	}
}
