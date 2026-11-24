package core

import (
	"strings"
	"testing"
)

const crmWithSeed = `
manifest: 1
name: CRM
slug: crm
tables:
  accounts:
    columns: { name: { type: text, required: true } }
    rls: { select: "true", insert: "true" }
actions:
  - id: seed
    kind: insert_data
    table: accounts
    args: { name: {} }
    rate_limit: 1000/min
queries:
  - id: list
    sql: select name from accounts
    rate_limit: 1000/min
`

const billingImporter = `
manifest: 1
name: Billing
slug: billing
imports: [crm.accounts_v1]
queries:
  - id: q
    sql: select name from accounts_v1
    rate_limit: 1000/min
`

const crmWithExport = `
manifest: 1
name: CRM
slug: crm
tables:
  accounts:
    columns: { name: { type: text, required: true } }
    rls: { select: "true", insert: "true" }
actions:
  - id: seed
    kind: insert_data
    table: accounts
    args: { name: {} }
    rate_limit: 1000/min
exports:
  - name: accounts_v1
    visibility: public
    sql: select name from accounts
    columns: { name: text }
queries:
  - id: list
    sql: select name from accounts
    rate_limit: 1000/min
`

func TestContentPathWorkspaceScoped(t *testing.T) {
	f := setup(t)
	resA, err := f.publish(t, f.wsA, f.owner, crmWithSeed)
	must(t, err)
	var cpA string
	must(t, f.s.DB.QueryRow(ctx, `select content_path from flutics.apps where id = $1`, resA.App.ID).Scan(&cpA))
	if cpA != "/w/ws-a/apps/crm" {
		t.Fatalf("ws-a content_path: %q", cpA)
	}
	_, err = f.publish(t, f.wsB, f.owner, crmWithSeed)
	must(t, err)
	refA, err := f.s.FindAppOnContentOrigin(ctx, "ws-a", "crm")
	must(t, err)
	if refA.WorkspaceID != f.wsA.ID {
		t.Fatal("ws-a content path")
	}
	refB, err := f.s.FindAppOnContentOrigin(ctx, "ws-b", "crm")
	must(t, err)
	if refB.WorkspaceID != f.wsB.ID || refB.ContentPath != "/w/ws-b/apps/crm" {
		t.Fatalf("ws-b: %+v", refB)
	}
	if _, err := f.s.FindAppOnContentOrigin(ctx, "", "crm"); err == nil {
		t.Fatal("unscoped content slug must not resolve")
	}
}

func TestFindAppRejectsSlug(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithSeed)
	must(t, err)
	_, err = f.publish(t, f.wsB, f.owner, crmWithSeed)
	must(t, err)
	_, err = f.s.FindApp(ctx, "crm")
	if status(err) != 400 || !strings.Contains(err.Error(), "workspace") {
		t.Fatalf("FindApp slug: %v", err)
	}
}

func TestAppSlugUniquePerWorkspace(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithSeed)
	must(t, err)
	_, err = f.publish(t, f.wsB, f.owner, crmWithSeed)
	must(t, err)

	aCRM, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("crm"))
	must(t, err)
	bCRM, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsB.ID), AppSlug("crm"))
	must(t, err)
	if aCRM.ID == bCRM.ID {
		t.Fatal("expected distinct app ids")
	}

	must(t, f.s.AddMember(ctx, f.wsB.ID, f.alice.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, f.wsB.ID, "user", f.alice.ID, []string{f.s.BuiltinRoleID(ctx, "Builder")}))
	aliceA := f.ident(t, f.alice, f.wsA)
	aliceB := f.ident(t, f.alice, f.wsB)

	if _, err := f.s.RunAction(ctx, aCRM.ID, "seed", map[string]any{"name": "Acme A"}, aliceA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RunAction(ctx, bCRM.ID, "seed", map[string]any{"name": "Acme B"}, aliceB, nil); err != nil {
		t.Fatal(err)
	}

	ra, err := f.s.RunQuery(ctx, aCRM.ID, "list", nil, aliceA)
	must(t, err)
	rb, err := f.s.RunQuery(ctx, bCRM.ID, "list", nil, aliceB)
	must(t, err)
	if len(ra.Rows) != 1 || ra.Rows[0]["name"] != "Acme A" {
		t.Fatalf("ws-a data: %+v", ra.Rows)
	}
	if len(rb.Rows) != 1 || rb.Rows[0]["name"] != "Acme B" {
		t.Fatalf("ws-b data: %+v", rb.Rows)
	}

	var schemaA, schemaB string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, aCRM.ID).Scan(&schemaA))
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, bCRM.ID).Scan(&schemaB))
	if schemaA == schemaB {
		t.Fatal("schema names must differ")
	}
}

func TestImportWithinWorkspace(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithExport)
	must(t, err)
	_, err = f.publish(t, f.wsA, f.owner, billingImporter)
	must(t, err)
	bill, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("billing"))
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunQuery(ctx, bill.ID, "q", nil, alice); err != nil {
		t.Fatal(err)
	}
}

func TestCrossWorkspaceImportRejected(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithExport)
	must(t, err)
	_, err = f.publish(t, f.wsB, f.owner, billingImporter)
	if status(err) != 422 || !strings.Contains(err.Error(), "another workspace") {
		t.Fatalf("expected cross-workspace import rejection, got %v", err)
	}
}

func TestRepairWithDuplicateSlugs(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithSeed)
	must(t, err)
	_, err = f.publish(t, f.wsB, f.owner, crmWithSeed)
	must(t, err)
	n, err := f.s.RepairDatabase(ctx, nil)
	if err != nil || n < 2 {
		t.Fatalf("repair: n=%d err=%v", n, err)
	}
}
