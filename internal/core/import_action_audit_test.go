package core

import (
	"encoding/json"
	"strings"
	"testing"
)

const importAuditCRM = `
manifest: 1
name: CRM
slug: crm
owners: [group:sales-ops]
tables:
  deals:
    columns:
      title: { type: text, required: true }
      amount: { type: number }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id() or has_group('sales-ops')"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id() or has_group('sales-ops')"
actions:
  - id: create_deal
    kind: insert_data
    table: deals
    args: { title: {}, amount: { optional: true } }
    rate_limit: 1000/min
  - id: update_deal
    kind: merge_data
    table: deals
    key: [id]
    args: { id: {}, title: { optional: true } }
    rate_limit: 1000/min
exports:
  - name: deals_v1
    visibility: protected
    share_with: [app:report]
    sql: select id, title, amount, owner_id from deals
    columns: { id: uuid, title: text, amount: number, owner_id: uuid }
  - name: create_deal
    kind: action
    visibility: protected
    share_with: [app:report]
  - name: update_deal
    kind: action
    visibility: protected
    share_with: [app:report]
`

func importAuditImporter(imports []string) string {
	return importAuditImporterSlug("report", imports, "select title from deals_v1")
}

func importAuditImporterSlug(slug string, imports []string, querySQL string) string {
	man := "manifest: 1\nname: " + slug + "\nslug: " + slug + "\nimports: [" + strings.Join(imports, ", ") + "]\n"
	if querySQL != "" {
		man += "queries:\n  - id: q\n    rate_limit: 1000/min\n    sql: " + querySQL + "\n"
	}
	return man
}

func latestImportAudit(t *testing.T, f *fixture) (outcome string, wsID, actorID, targetID, appSlug string, details map[string]any, httpStatus *int) {
	t.Helper()
	var raw []byte
	err := f.s.DB.QueryRow(ctx, `select outcome, workspace_id::text, coalesce(actor_id::text,''), target_id, coalesce(app_slug,''), details, http_status
		from flutics.audit_events where action = 'action.import_call' order by id desc limit 1`).
		Scan(&outcome, &wsID, &actorID, &targetID, &appSlug, &raw, &httpStatus)
	must(t, err)
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return outcome, wsID, actorID, targetID, appSlug, details, httpStatus
}

func TestImportActionAuditHappyPath(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, importAuditCRM)
	must(t, err)
	rep, err := f.publish(t, f.wsA, f.builder, importAuditImporter([]string{"crm.deals_v1", "crm.create_deal"}))
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm.create_deal", map[string]any{"title": "Audited"}, alice, nil); err != nil {
		t.Fatal(err)
	}
	outcome, wsID, actorID, targetID, appSlug, details, httpStatus := latestImportAudit(t, f)
	if outcome != "ok" || wsID != f.wsA.ID || actorID != f.alice.ID || targetID != "create_deal" || appSlug != "crm" {
		t.Fatalf("audit row: outcome=%q ws=%q actor=%q target=%q app=%q", outcome, wsID, actorID, targetID, appSlug)
	}
	if httpStatus != nil {
		t.Fatalf("http_status on success: %v", httpStatus)
	}
	if details["source_app"] != "report" || details["target_app"] != "crm" || details["action"] != "create_deal" {
		t.Fatalf("meta: %+v", details)
	}
	if _, ok := details["error"]; ok {
		t.Fatalf("success audit must not include error: %+v", details)
	}
}

func TestImportActionAuditUndeclared(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, importAuditCRM)
	must(t, err)
	rep, err := f.publish(t, f.wsA, f.builder, importAuditImporter([]string{"crm.deals_v1"}))
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm.create_deal", map[string]any{"title": "nope"}, alice, nil); status(err) != 404 {
		t.Fatalf("want 404, got %v", err)
	}
	outcome, _, _, _, _, details, st := latestImportAudit(t, f)
	if outcome != "denied" || st == nil || *st != 404 {
		t.Fatalf("audit: outcome=%q status=%v", outcome, st)
	}
	if _, ok := details["error"]; ok {
		t.Fatalf("audit must not store raw error text: %+v", details)
	}
	if details["source_app"] == nil || details["target_app"] == nil {
		t.Fatalf("missing source/target: %+v", details)
	}
}

func TestImportActionAuditMissingExporter(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, importAuditCRM)
	must(t, err)
	rep, err := f.publish(t, f.wsA, f.builder, importAuditImporter([]string{"crm.deals_v1", "crm.create_deal"}))
	must(t, err)
	crm, _ := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "crm")
	must(t, f.s.deleteApp(ctx, crm.ID, false)) // workspace-style: importer kept to assert missing exporter
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm.create_deal", map[string]any{"title": "nope"}, alice, nil); !isNotFound(err) {
		t.Fatalf("want not found, got %v", err)
	}
	outcome, _, _, _, _, _, st := latestImportAudit(t, f)
	if outcome != "denied" || st == nil || *st != 404 {
		t.Fatalf("audit: outcome=%q status=%v", outcome, st)
	}
}

func isNotFound(err error) bool {
	if err == ErrNotFound {
		return true
	}
	if e, ok := AsError(err); ok && e.Status == 404 {
		return true
	}
	return false
}

func TestImportActionAuditUngranted(t *testing.T) {
	f := setup(t)
	// Protected action export with no share_with → pending grant for any importer.
	crmNoShare := strings.Replace(importAuditCRM,
		"  - name: create_deal\n    kind: action\n    visibility: protected\n    share_with: [app:report]",
		"  - name: create_deal\n    kind: action\n    visibility: protected", 1)
	_, err := f.publish(t, f.wsA, f.owner, crmNoShare)
	must(t, err)
	pending, err := f.publish(t, f.wsA, f.builder, importAuditImporterSlug("pending-imp", []string{"crm.create_deal"}, ""))
	must(t, err)
	if find(pending.Imports, "crm.create_deal").Status != "pending" {
		t.Fatalf("expected pending import, got %+v", pending.Imports)
	}
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, pending.App.ID, "crm.create_deal", map[string]any{"title": "nope"}, alice, nil); status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
	outcome, _, _, _, _, details, st := latestImportAudit(t, f)
	if outcome != "denied" || st == nil || *st != 403 {
		t.Fatalf("audit: outcome=%q status=%v", outcome, st)
	}
	if details["source_app"] != "pending-imp" {
		t.Fatalf("meta: %+v", details)
	}
}

func TestImportActionAuditRLSDenied(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, importAuditCRM)
	must(t, err)
	rep, err := f.publish(t, f.wsA, f.builder, importAuditImporter([]string{"crm.deals_v1", "crm.create_deal", "crm.update_deal"}))
	must(t, err)
	crm, _ := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "crm")
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	res, err := f.s.RunAction(ctx, crm.ID, "create_deal", map[string]any{"title": "Alice only"}, alice, nil)
	must(t, err)
	dealID := fmtID(res.Rows[0]["id"])
	if dealID == "" {
		t.Fatalf("deal id: %+v", res.Rows[0]["id"])
	}
	if _, err := f.s.RunAction(ctx, rep.App.ID, "crm.update_deal", map[string]any{"id": dealID, "title": "hijack"}, bob, nil); status(err) != 403 {
		t.Fatalf("RLS deny expected 403, got %v", err)
	}
	outcome, _, actorID, _, _, details, st := latestImportAudit(t, f)
	if outcome != "denied" || actorID != f.bob.ID || st == nil || *st != 403 {
		t.Fatalf("audit: outcome=%q actor=%q status=%v", outcome, actorID, st)
	}
	if details["action"] != "update_deal" {
		t.Fatalf("meta: %+v", details)
	}
}
