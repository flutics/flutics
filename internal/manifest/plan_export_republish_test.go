package manifest

import (
	"slices"
	"strings"
	"testing"
)

func TestRepublishExportSkipsUnchanged(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	m := mustParse(t, `manifest: 1
name: X
slug: x
tables:
  items:
    columns: { id: { type: uuid } }
exports:
  - name: items_v1
    sql: select id from items where deleted_at is null
    columns: { id: uuid }
`)
	p := BuildPlan(m, m, n)
	for _, st := range p.Steps {
		if st.Op == "drop_export_views" || st.Op == "drop_export_view" {
			t.Fatalf("unchanged republish must not drop exports; got %s %s", st.Op, st.Target)
		}
		if st.Op == "replace_export_view" || st.Op == "create_export_view" {
			t.Fatalf("unchanged export should skip DDL; got %s", st.Op)
		}
	}
}

func TestRepublishExportUsesReplaceNotDrop(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	old := mustParse(t, `manifest: 1
name: X
slug: x
tables:
  items:
    columns: { id: { type: uuid }, title: { type: text } }
exports:
  - name: items_v1
    sql: select id, title from items where deleted_at is null
    columns: { id: uuid, title: text }
`)
	next := mustParse(t, `manifest: 1
name: X
slug: x
tables:
  items:
    columns: { id: { type: uuid }, title: { type: text } }
exports:
  - name: items_v1
    sql: select id, coalesce(title, '') as title from items where deleted_at is null
    columns: { id: uuid, title: text }
`)
	p := BuildPlan(old, next, n)
	var rep *Step
	for i := range p.Steps {
		if p.Steps[i].Op == "drop_export_views" || p.Steps[i].Op == "drop_export_view" {
			t.Fatalf("republish must not drop export views: %v", p.Steps[i])
		}
		if p.Steps[i].Op == "replace_export_view" && p.Steps[i].Target == "items_v1" {
			rep = &p.Steps[i]
		}
	}
	if rep == nil {
		t.Fatal("expected replace_export_view for SQL tweak")
	}
	if !slices.ContainsFunc(rep.SQL, func(s string) bool { return strings.HasPrefix(s, "create or replace view") }) {
		t.Fatalf("expected create or replace; got %q", rep.SQL)
	}
}
