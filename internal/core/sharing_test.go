package core

import (
	"strings"
	"testing"
	"time"
)

const crmApp = `
manifest: 1
name: CRM
slug: crm
owners: [group:sales-ops]
tables:
  companies:
    visibility: public
    columns: { name: { type: text, required: true } }
    rls: { select: "true", insert: "true" }
  deals:
    columns:
      title: { type: text, required: true }
      amount: { type: number }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id() or has_group('sales-ops')"
      insert: "owner_id = current_user_id()"
actions:
  - id: create_deal
    kind: insert_data
    table: deals
    args: { title: {}, amount: { optional: true } }
    rate_limit: 1000/min
exports:
  - name: deals_v1
    visibility: protected
    share_with: [app:report, workspace:ws-b]
    sql: select id, title, amount, owner_id from deals
    columns: { id: uuid, title: text, amount: number, owner_id: uuid }
  - name: secret_v1
    visibility: private
    sql: select id, title from deals
    columns: { id: uuid, title: text }
  - name: create_deal
    kind: action
    visibility: protected
    share_with: [app:report]
`

func find(imps []ImportInfo, ref string) ImportInfo {
	for _, i := range imps {
		if i.Ref == ref {
			return i
		}
	}
	return ImportInfo{}
}

func importer(slug string, imports []string, sql string) string {
	return "manifest: 1\nname: " + slug + "\nslug: " + slug + "\nimports: [" + strings.Join(imports, ", ") + "]\nqueries:\n  - id: q\n    rate_limit: 1000/min\n    sql: " + sql + "\n"
}

func TestSharingVisibilityLevels(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmApp)
	must(t, err)
	crm, _ := f.s.FindApp(ctx, "crm")
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	if _, err := f.s.RunAction(ctx, crm.ID, "create_deal", map[string]any{"title": "Alice deal", "amount": 10.0}, alice, nil); err != nil {
		t.Fatal(err)
	}
	f.s.RunAction(ctx, crm.ID, "create_deal", map[string]any{"title": "Bob deal", "amount": 5.0}, bob, nil)

	// protected + share_with app:report -> approved by the exporter's manifest.
	rep, err := f.publish(t, f.wsA, f.builder, importer("report", []string{"crm.deals_v1", "crm.create_deal"}, "select title from deals_v1 order by title"))
	must(t, err)
	if i := find(rep.Imports, "crm.deals_v1"); i.Status != "approved" || i.Via != "app" {
		t.Fatalf("expected approved import via app grant, got %+v", rep.Imports)
	}
	r, err := f.s.RunQuery(ctx, rep.App.ID, "q", nil, alice)
	must(t, err)
	// End-user RLS still applies through the export view: Alice sees only her deal.
	if r.RowCount != 1 || r.Rows[0]["title"] != "Alice deal" {
		t.Fatalf("RLS must apply through export views, got %+v", r.Rows)
	}
	// Writes go through the exporter's action, as the end user.
	w, err := f.s.RunAction(ctx, rep.App.ID, "crm.create_deal", map[string]any{"title": "Via report"}, bob, nil)
	must(t, err)
	if w.Rows[0]["owner_id"] != f.bob.ID {
		t.Fatal("imported action must run as the caller")
	}
	// The importer's DB role has SELECT only on the view: no direct cross-app writes.
	rt, _ := f.s.runtimeFor(ctx, rep.App.ID)
	tx, err := f.s.beginSession(ctx, rt, alice, false, 5*time.Second)
	must(t, err)
	_, err = tx.Exec(ctx, "insert into deals_v1(title) values ('direct')")
	tx.Rollback(ctx)
	if err == nil {
		t.Fatal("importer must not write through an export view")
	}

	// protected, not shared -> pending until the exporter's owner or an admin approves.
	other, err := f.publish(t, f.wsA, f.builder, importer("other", []string{"crm.deals_v1", "crm.create_deal"}, "select count(*) as n from deals_v1"))
	must(t, err)
	if find(other.Imports, "crm.deals_v1").Status != "pending" {
		t.Fatalf("expected pending, got %+v", other.Imports)
	}
	if _, err := f.s.RunQuery(ctx, other.App.ID, "q", nil, alice); status(err) != 403 {
		t.Fatalf("pending import must be denied by the database, got %v", err)
	}
	if _, err := f.s.RunAction(ctx, other.App.ID, "crm.create_deal", map[string]any{"title": "nope"}, alice, nil); status(err) != 403 {
		t.Fatalf("pending action import must be denied, got %v", err)
	}
	gid := *find(other.Imports, "crm.deals_v1").GrantID
	if err := f.s.DecideGrant(ctx, gid, f.builder.ID, "approved"); status(err) != 403 {
		t.Fatalf("the importer's builder cannot approve, got %v", err)
	}
	if err := f.s.DecideGrant(ctx, gid, f.carol.ID, "approved"); err != nil {
		t.Fatalf("a member of the exporter's owner group can approve: %v", err)
	}
	if _, err := f.s.RunQuery(ctx, other.App.ID, "q", nil, alice); err != nil {
		t.Fatalf("approved import must work: %v", err)
	}
	must(t, f.s.DecideGrant(ctx, gid, f.owner.ID, "revoked"))
	if _, err := f.s.RunQuery(ctx, other.App.ID, "q", nil, alice); status(err) != 403 {
		t.Fatalf("revoked import must be denied, got %v", err)
	}

	// public -> any app in the same workspace, no approval.
	pub, err := f.publish(t, f.wsA, f.builder, importer("pub", []string{"crm.companies"}, "select count(*) as n from companies"))
	must(t, err)
	if pub.Imports[0].Status != "approved" || pub.Imports[0].Via != "public" {
		t.Fatalf("public import should be approved, got %+v", pub.Imports)
	}
	if _, err := f.s.RunQuery(ctx, pub.App.ID, "q", nil, alice); err != nil {
		t.Fatal(err)
	}

	// private -> cannot be imported at all.
	if _, err := f.publish(t, f.wsA, f.builder, importer("priv", []string{"crm.secret_v1"}, "select 1")); status(err) != 422 {
		t.Fatalf("private export import must fail, got %v", err)
	}
	if _, err := f.publish(t, f.wsA, f.builder, importer("priv2", []string{"crm.deals"}, "select 1")); status(err) != 422 {
		t.Fatalf("private table import must fail, got %v", err)
	}

	// Cross-workspace: public is not enough; a workspace grant is required.
	dana, err := f.s.CreateUser(ctx, f.org, "dana@t.test", "dana", "password-123", "local", nil)
	must(t, err)
	must(t, f.s.AddMember(ctx, f.wsB.ID, dana.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, f.wsB.ID, "user", dana.ID, []string{f.s.BuiltinRoleID(ctx, "Owner")}))
	fin, err := f.publish(t, f.wsB, dana, importer("fin", []string{"crm.companies", "crm.deals_v1"}, "select count(*) as n from companies"))
	must(t, err)
	if i := find(fin.Imports, "crm.companies"); i.Status != "pending" {
		t.Fatalf("public export in another workspace needs a grant, got %+v", i)
	}
	if i := find(fin.Imports, "crm.deals_v1"); i.Status != "approved" || i.Via != "workspace" {
		t.Fatalf("share_with workspace:ws-b should grant deals_v1, got %+v", i)
	}
	ownerB := f.ident(t, dana, f.wsB)
	if _, err := f.s.RunQuery(ctx, fin.App.ID, "q", nil, ownerB); status(err) != 403 {
		t.Fatalf("cross-workspace public import must be denied without grant, got %v", err)
	}
	if _, err := f.s.ShareExport(ctx, "crm", "companies", "workspace:ws-b", f.builder.ID); status(err) != 403 {
		t.Fatalf("only owners/admins can share, got %v", err)
	}
	if _, err := f.s.ShareExport(ctx, "crm", "companies", "workspace:ws-b", f.owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RunQuery(ctx, fin.App.ID, "q", nil, ownerB); err != nil {
		t.Fatalf("workspace grant must allow access: %v", err)
	}

	// Republishing the exporter keeps approved importers working (views are recreated).
	_, err = f.publish(t, f.wsA, f.owner, crmApp)
	must(t, err)
	if _, err := f.s.RunQuery(ctx, rep.App.ID, "q", nil, alice); err != nil {
		t.Fatalf("import must survive exporter republish: %v", err)
	}
	// Removing a share_with target revokes the manifest grant.
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(strings.Replace(crmApp, "share_with: [app:report, workspace:ws-b]", "share_with: [workspace:ws-b]", 1)),
		Bundle: []byte("x"), ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)})
	must(t, err)
	if _, err := f.s.RunQuery(ctx, rep.App.ID, "q", nil, alice); status(err) != 403 {
		t.Fatalf("unshared import must be denied, got %v", err)
	}
	grants, err := f.s.ListGrants(ctx, f.wsA.ID, f.wsA.Slug, f.owner.ID)
	must(t, err)
	if len(grants) < 4 {
		t.Fatalf("expected grants listed, got %d", len(grants))
	}
}
