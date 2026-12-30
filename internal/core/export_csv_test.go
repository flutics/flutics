package core

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
)

const leadsApp = `
manifest: 1
name: Leads
slug: leads
tables:
  leads:
    columns:
      name: { type: text, required: true }
      stage: { type: enum, values: [new, won], default: new }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id()"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id()"
actions:
  - id: add_lead
    kind: insert_data
    table: leads
    args:
      name: {}
      stage: { type: enum, values: [new, won], optional: true }
    rate_limit: 1000/min
  - id: sync_lead
    kind: merge_data
    upsert: true
    table: leads
    key: [id]
    args:
      id: { type: uuid }
      name: { optional: true }
      stage: { type: enum, values: [new, won], optional: true }
    rate_limit: 1000/min
`

func exportRows(t *testing.T, f *fixture, app string, o ExportOpts, id *Identity) [][]string {
	t.Helper()
	var b bytes.Buffer
	n, err := f.s.ExportCSV(ctx, app, "leads", &b, o, id)
	must(t, err)
	recs, err := csv.NewReader(&b).ReadAll()
	must(t, err)
	if n != len(recs)-1 {
		t.Fatalf("returned %d rows, csv has %d", n, len(recs)-1)
	}
	return recs
}

func TestExportCSV(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, leadsApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	in := "name,stage\nZed,won\nAnn,new\n=cmd(),new\n\"Smith, J\",won\n"
	_, err = f.s.ImportCSV(ctx, app, "leads", strings.NewReader(in), ImportOpts{}, alice)
	must(t, err)
	_, err = f.s.ImportCSV(ctx, app, "leads", strings.NewReader("name\nBob's lead\n"), ImportOpts{}, bob)
	must(t, err)

	all := exportRows(t, f, app, ExportOpts{Columns: []string{"name", "stage"}}, alice)
	if len(all) != 5 || all[0][0] != "name" {
		t.Fatalf("alice sees %v", all)
	}
	if got := exportRows(t, f, app, ExportOpts{Columns: []string{"name"}}, bob); len(got) != 2 || got[1][0] != "Bob's lead" {
		t.Fatalf("RLS: bob must see only his row, got %v", got)
	}
	want := func(name string, o ExportOpts, first string, n int) {
		t.Helper()
		got := exportRows(t, f, app, o, alice)
		if len(got) != n+1 || (n > 0 && got[1][0] != first) {
			t.Errorf("%s: %v", name, got)
		}
	}
	want("filter", ExportOpts{Columns: []string{"name"}, Filter: map[string]string{"stage": "won"}, Sort: "name"}, "Smith, J", 2)
	want("sort desc", ExportOpts{Columns: []string{"name"}, Sort: "-name"}, "Zed", 4)
	want("q", ExportOpts{Columns: []string{"name"}, Q: "ann"}, "Ann", 1)
	want("q escapes wildcards", ExportOpts{Columns: []string{"name"}, Q: "%"}, "", 0)
	want("limit", ExportOpts{Columns: []string{"name"}, Sort: "-name", Limit: 1}, "Zed", 1) // not "name": punctuation order is collation-dependent
	if got := exportRows(t, f, app, ExportOpts{}, alice); got[0][0] != "id" || len(got[0]) != 4 || len(got[1][0]) != 36 {
		t.Fatalf("default columns: %v", got[0])
	}
	for _, bad := range []ExportOpts{{Columns: []string{"nope"}}, {Filter: map[string]string{"x\" or 1=1 --": "1"}}, {Sort: "nope"}} {
		if _, err := f.s.ExportCSV(ctx, app, "leads", &bytes.Buffer{}, bad, alice); status(err) != 400 {
			t.Errorf("%+v: want 400, got %v", bad, err)
		}
	}
	ext := *alice
	ext.Kind = "external"
	if _, err := f.s.ExportCSV(ctx, app, "leads", &bytes.Buffer{}, ExportOpts{}, &ext); status(err) != 403 {
		t.Errorf("external: %v", err)
	}
	if _, err := f.s.ExportCSV(ctx, app, "missing", &bytes.Buffer{}, ExportOpts{}, alice); status(err) != 404 {
		t.Errorf("unknown table: %v", err)
	}
}

func TestExportCSVLargeRoundTrip(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, leadsApp)
	must(t, err)
	app := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	var b strings.Builder
	b.WriteString("name\n")
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&b, "lead %d\n", i)
	}
	_, err = f.s.ImportCSV(ctx, app, "leads", strings.NewReader(b.String()), ImportOpts{}, alice)
	must(t, err)
	got := exportRows(t, f, app, ExportOpts{}, alice)
	if len(got) != 5001 {
		t.Fatalf("exported %d rows", len(got)-1)
	}
	// Re-importing the export with id as the key changes nothing.
	var out bytes.Buffer
	_, err = f.s.ExportCSV(ctx, app, "leads", &out, ExportOpts{}, alice)
	must(t, err)
	r, err := f.s.ImportCSV(ctx, app, "leads", &out, ImportOpts{Key: "id"}, alice)
	must(t, err)
	if r.Failed != 0 || r.Written != 5000 || len(exportRows(t, f, app, ExportOpts{}, alice)) != 5001 {
		t.Fatalf("round trip: %+v", r)
	}
}
