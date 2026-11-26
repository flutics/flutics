package manifest

import (
	"strings"
	"testing"
)

func TestTopoTablesDeferCyclicRefFK(t *testing.T) {
	m := mustParse(t, `
manifest: 1
name: Cycle
slug: cycle
toolchain: "2026.10"
tables:
  purchase_draft_lines:
    columns:
      draft_id: { type: ref, table: purchase_drafts, required: true }
      alert_id: { type: ref, table: stock_alerts }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
  purchase_drafts:
    columns:
      title: { type: text }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
  stock_alerts:
    columns:
      item_id: { type: ref, table: items, required: true }
      draft_line_id: { type: ref, table: purchase_draft_lines }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
      update: "true"
      delete: "true"
`)
	n := Names{Schema: "app_cycle", ExportSchema: "exports_app_cycle", Role: "app_cycle_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	p := BuildPlan(nil, m, n)
	var createStock, createLines string
	var fkDraftLine int
	for _, s := range p.Steps {
		if s.Op == "create_table" && s.Target == "stock_alerts" {
			createStock = strings.Join(s.SQL, "\n")
		}
		if s.Op == "create_table" && s.Target == "purchase_draft_lines" {
			createLines = strings.Join(s.SQL, "\n")
		}
		if s.Op == "add_foreign_key" && s.Target == "stock_alerts.draft_line_id" {
			fkDraftLine++
		}
	}
	if createStock == "" || createLines == "" {
		t.Fatal("expected create_table for stock_alerts and purchase_draft_lines")
	}
	if strings.Contains(createStock, "stock_alerts_draft_line_id_fkey") {
		t.Fatalf("stock_alerts create must not include draft_line_id FK (cycle deferred)")
	}
	if !strings.Contains(createLines, `references "app_cycle"."stock_alerts"`) {
		t.Fatalf("purchase_draft_lines should reference stock_alerts on create, got:\n%s", createLines)
	}
	if fkDraftLine != 1 {
		t.Fatalf("expected one add_foreign_key for stock_alerts.draft_line_id, got %d", fkDraftLine)
	}
}
