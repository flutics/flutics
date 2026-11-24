package core

import (
	"strings"
	"testing"
)

func appYAML(slug, name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(notesApp, "slug: notes", "slug: "+slug), "name: Notes", "name: "+name)
}

func TestFolderCRUD(t *testing.T) {
	f := setup(t)
	root, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Finance", f.owner.ID)
	must(t, err)
	if root.ParentID != nil {
		t.Fatal("root folder must have nil parent")
	}
	// duplicate name per parent refused
	if _, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Finance", f.owner.ID); status(err) != 409 {
		t.Fatalf("duplicate root folder: got %v want 409", err)
	}
	// same name under a different parent is fine
	sub, err := f.s.CreateFolder(ctx, f.wsA.ID, &root.ID, "Reports", f.owner.ID)
	must(t, err)
	if _, err := f.s.CreateFolder(ctx, f.wsA.ID, &sub.ID, "Finance", f.owner.ID); err != nil {
		t.Fatalf("same name under other parent: %v", err)
	}
	// blank name refused
	if _, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "  ", f.owner.ID); status(err) != 400 {
		t.Fatalf("blank name: got %v want 400", err)
	}
	// parent from another workspace refused
	if _, err := f.s.CreateFolder(ctx, f.wsB.ID, &root.ID, "Nope", f.owner.ID); status(err) != 400 {
		t.Fatalf("cross-workspace parent: got %v want 400", err)
	}
	// rename
	if ren, err := f.s.RenameFolder(ctx, f.wsA.ID, root.ID, "Accounting"); err != nil || ren.Name != "Accounting" {
		t.Fatalf("rename: %v %v", ren, err)
	}
	// cycle: move root under its own descendant
	if _, err := f.s.MoveFolder(ctx, f.wsA.ID, root.ID, &sub.ID); status(err) != 400 {
		t.Fatalf("cycle move: got %v want 400", err)
	}
	// depth: build chain root(1)/sub(2)+3 more = 5, then one deeper must fail
	deep := sub
	for i := 3; i <= 5; i++ {
		d, err := f.s.CreateFolder(ctx, f.wsA.ID, &deep.ID, string(rune('a'+i)), f.owner.ID)
		must(t, err)
		deep = d
	}
	if _, err := f.s.CreateFolder(ctx, f.wsA.ID, &deep.ID, "too-deep", f.owner.ID); status(err) != 400 {
		t.Fatalf("depth 6: got %v want 400", err)
	}
	// moving a subtree so it ends deeper than 5 must fail: fresh root2 with child, move root2 under deep(5)
	r2, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "R2", f.owner.ID)
	must(t, err)
	r2c, err := f.s.CreateFolder(ctx, f.wsA.ID, &r2.ID, "R2 child", f.owner.ID)
	must(t, err)
	_ = r2c
	if _, err := f.s.MoveFolder(ctx, f.wsA.ID, r2.ID, &deep.ID); status(err) != 400 {
		t.Fatalf("deep subtree move: got %v want 400", err)
	}
	// listing children of root: sub only (+names)
	kids, err := f.s.ListFolders(ctx, f.wsA.ID, &root.ID)
	must(t, err)
	if len(kids) != 1 || kids[0].Name != "Reports" {
		t.Fatalf("children: %+v", kids)
	}
	// path
	path, err := f.s.FolderPath(ctx, f.wsA.ID, deep.ID)
	must(t, err)
	if len(path) != 5 || FolderPathString(path) == "" {
		t.Fatalf("path len %d", len(path))
	}
	// delete non-empty refused
	if err := f.s.DeleteFolder(ctx, f.wsA.ID, root.ID); status(err) != 400 {
		t.Fatalf("delete non-empty: got %v want 400", err)
	}
	// delete empty works (r2 has a child; use r2c)
	must(t, f.s.DeleteFolder(ctx, f.wsA.ID, r2c.ID))
	must(t, f.s.DeleteFolder(ctx, f.wsA.ID, r2.ID))
	// 404 outside workspace
	if _, err := f.s.GetFolder(ctx, f.wsB.ID, root.ID); status(err) != 404 {
		t.Fatalf("cross-ws get: got %v want 404", err)
	}
}

func TestFolderDeleteRefusesApps(t *testing.T) {
	f := setup(t)
	dir, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Dir", f.owner.ID)
	must(t, err)
	app, err := f.publish(t, f.wsA, f.builder, appYAML("notes", "Notes"))
	must(t, err)
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, app.App.ID, &dir.ID))
	if err := f.s.DeleteFolder(ctx, f.wsA.ID, dir.ID); status(err) != 400 {
		t.Fatalf("delete folder with app: got %v want 400", err)
	}
	// move app back to root, now delete works
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, app.App.ID, nil))
	must(t, f.s.DeleteFolder(ctx, f.wsA.ID, dir.ID))
}

func TestSetAppFolderNeverGrants(t *testing.T) {
	f := setup(t)
	dir, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Dir", f.owner.ID)
	must(t, err)
	app, err := f.publish(t, f.wsA, f.builder, appYAML("notes", "Notes"))
	must(t, err)
	before := f.perms(t, f.viewer, f.wsA)
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, app.App.ID, &dir.ID))
	after := f.perms(t, f.viewer, f.wsA)
	if len(before) != len(after) {
		t.Fatal("moving an app changed workspace permissions")
	}
	if f.s.UserHasShareOnApp(ctx, f.viewer.ID, app.App.ID) {
		t.Fatal("moving an app must not create shares")
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*)::int from flutics.shares`).Scan(&n))
	if n != 0 {
		t.Fatalf("share rows created by move: %d", n)
	}
	// cross-workspace move refused (app not in wsB)
	if err := f.s.SetAppFolder(ctx, f.wsB.ID, app.App.ID, &dir.ID); status(err) != 404 {
		t.Fatalf("cross-ws app move: got %v want 404", err)
	}
}

func TestShareValidationOrderAndLifecycle(t *testing.T) {
	f := setup(t)
	dir, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Dir", f.owner.ID)
	must(t, err)
	missing := "99999999-9999-9999-9999-999999999999"
	// 1. target exists checked BEFORE sharing-enabled: 404 even while disabled
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &missing, nil, "user", &f.alice.ID); status(err) != 404 {
		t.Fatalf("missing target: got %v want 404", err)
	}
	// 2. sharing disabled → 403
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "user", &f.alice.ID); status(err) != 403 {
		t.Fatalf("disabled sharing: got %v want 403", err)
	}
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	if !f.s.SharingEnabled(ctx, f.wsA.ID) {
		t.Fatal("sharing not enabled")
	}
	// group of another workspace refused
	gB, err := f.s.CreateGroup(ctx, f.wsB.ID, "B group", "", "local", nil)
	must(t, err)
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "group", &gB.ID); status(err) != 404 {
		t.Fatalf("foreign group: got %v want 404", err)
	}
	// share with home workspace refused
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "workspace", &f.wsA.ID); status(err) != 400 {
		t.Fatalf("self-share: got %v want 400", err)
	}
	// unknown subject type
	bad := "team"
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, bad, &f.alice.ID); status(err) != 400 {
		t.Fatalf("bad subject_type: got %v want 400", err)
	}
	ep0 := f.s.SharesEpoch(ctx, f.wsA.ID)
	// user share ok, epoch bumped
	sh, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, strp(t, f, "notes"), "user", &f.alice.ID)
	if err != nil {
		// fall back: share the folder instead
		sh, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "user", &f.alice.ID)
		must(t, err)
	}
	if sh.Level == nil || *sh.Level != ShareLevelOperate {
		t.Fatalf("level: %v", sh.Level)
	}
	if f.s.SharesEpoch(ctx, f.wsA.ID) != ep0+1 {
		t.Fatal("epoch not bumped on grant")
	}
	// duplicate → 409
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, sh.FolderID, sh.AppID, "user", &f.alice.ID); status(err) != 409 {
		t.Fatalf("dup share: got %v want 409", err)
	}
	// public share: level null, subject null
	pub, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "public", nil)
	must(t, err)
	if pub.Level != nil || pub.SubjectID != nil {
		t.Fatalf("public share must have null level/subject: %+v", pub)
	}
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "public", nil); status(err) != 409 {
		t.Fatalf("dup public: got %v want 409", err)
	}
	// revoke = hard delete + epoch bump
	ep1 := f.s.SharesEpoch(ctx, f.wsA.ID)
	rev, err := f.s.RevokeShare(ctx, f.wsA.ID, ShareTarget{ShareID: pub.ID, FolderID: dir.ID})
	must(t, err)
	if rev.ID != pub.ID {
		t.Fatal("revoke returned wrong share")
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*)::int from flutics.shares where id = $1`, pub.ID).Scan(&n))
	if n != 0 {
		t.Fatal("revoked share row still present (must be hard delete)")
	}
	if f.s.SharesEpoch(ctx, f.wsA.ID) != ep1+1 {
		t.Fatal("epoch not bumped on revoke")
	}
	// revoke unknown / other workspace → 404
	if _, err := f.s.RevokeShare(ctx, f.wsA.ID, ShareTarget{ShareID: missing, FolderID: dir.ID}); status(err) != 404 {
		t.Fatalf("revoke missing: got %v want 404", err)
	}
	if _, err := f.s.RevokeShare(ctx, f.wsB.ID, ShareTarget{ShareID: sh.ID, FolderID: dir.ID}); status(err) != 404 {
		t.Fatalf("revoke cross-ws: got %v want 404", err)
	}
}

func strp(t *testing.T, f *fixture, slug string) *string {
	t.Helper()
	var id string
	if err := f.s.DB.QueryRow(ctx, `select id from flutics.apps where workspace_id = $1 and slug = $2`, f.wsA.ID, slug).Scan(&id); err != nil {
		return nil
	}
	return &id
}

func TestSharesForUserProjection(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	app, err := f.publish(t, f.wsA, f.builder, appYAML("notes", "Notes"))
	must(t, err)
	// folder share reaches app inside the folder subtree
	dir, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Dir", f.owner.ID)
	must(t, err)
	sub, err := f.s.CreateFolder(ctx, f.wsA.ID, &dir.ID, "Sub", f.owner.ID)
	must(t, err)
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, app.App.ID, &sub.ID))
	_, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, &dir.ID, nil, "user", &f.alice.ID)
	must(t, err)
	if !f.s.UserHasShareOnApp(ctx, f.alice.ID, app.App.ID) {
		t.Fatal("folder-subtree share not matched by UserHasShareOnApp")
	}
	if f.s.UserHasShareOnApp(ctx, f.bob.ID, app.App.ID) {
		t.Fatal("unshared user matched")
	}
	shared, err := f.s.SharesForUser(ctx, f.alice.ID)
	must(t, err)
	if len(shared) != 1 {
		t.Fatalf("shared apps: %+v", shared)
	}
	sp := shared[0]
	if sp.Slug != "notes" || sp.Level != ShareLevelOperate || sp.WorkspaceSlug != "ws-a" || sp.ViaName == "" {
		t.Fatalf("projection: %+v", sp)
	}
	// workspace-subject share reaches members of the subject workspace
	_, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &app.App.ID, "workspace", &f.wsB.ID)
	must(t, err)
	// carol is only in wsA groups; put bob in wsB to receive the workspace share
	must(t, f.s.AddMember(ctx, f.wsB.ID, f.bob.ID, "local"))
	if !f.s.UserHasShareOnApp(ctx, f.bob.ID, app.App.ID) {
		t.Fatal("workspace share not matched for member of subject workspace")
	}
	sharedB, err := f.s.SharesForUser(ctx, f.bob.ID)
	must(t, err)
	if len(sharedB) != 1 || sharedB[0].ViaName == "" {
		t.Fatalf("bob shared: %+v", sharedB)
	}
	// group share: carol is in the Sales Ops group of wsA (fixture)
	var gid string
	must(t, f.s.DB.QueryRow(ctx, `select id from flutics.groups where workspace_id = $1 limit 1`, f.wsA.ID).Scan(&gid))
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, app.App.ID, nil)) // back to root; direct app share needed now
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &app.App.ID, "group", &gid); err != nil {
		t.Fatalf("group share: %v", err)
	}
	if !f.s.UserHasShareOnApp(ctx, f.carol.ID, app.App.ID) {
		t.Fatal("group share not matched for group member")
	}
	// dedupe: alice has folder share + (workspace share does not apply); assert single entry per app
	shared2, err := f.s.SharesForUser(ctx, f.alice.ID)
	must(t, err)
	seen := map[string]int{}
	for _, x := range shared2 {
		seen[x.AppID]++
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("app %s listed %d times", id, n)
		}
	}
	// payload shape: projection fields only (no members/settings/manifests possible)
	for _, x := range shared2 {
		if x.Name == "" || x.WorkspaceSlug == "" {
			t.Fatalf("bad projection %+v", x)
		}
	}
}

func TestRemoveMemberCascadesSharesAndPins(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	app, err := f.publish(t, f.wsA, f.builder, appYAML("notes", "Notes"))
	must(t, err)
	_, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &app.App.ID, "user", &f.alice.ID)
	must(t, err)
	must(t, f.s.SetPin(ctx, f.alice.ID, app.App.ID))
	ep0 := f.s.SharesEpoch(ctx, f.wsA.ID)
	must(t, f.s.RemoveMember(ctx, f.wsA.ID, f.alice.ID))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*)::int from flutics.shares where subject_id = $1`, f.alice.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("shares survived RemoveMember: %d", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*)::int from flutics.app_pins where user_id = $1`, f.alice.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("pins survived RemoveMember: %d", n)
	}
	if f.s.SharesEpoch(ctx, f.wsA.ID) == ep0 {
		t.Fatal("epoch not bumped by RemoveMember cascade")
	}
	if f.s.UserHasShareOnApp(ctx, f.alice.ID, app.App.ID) {
		t.Fatal("removed member still has share access")
	}
}

func TestPins(t *testing.T) {
	f := setup(t)
	app, err := f.publish(t, f.wsA, f.builder, appYAML("notes", "Notes"))
	must(t, err)
	must(t, f.s.SetPin(ctx, f.alice.ID, app.App.ID))
	must(t, f.s.SetPin(ctx, f.alice.ID, app.App.ID)) // idempotent
	pins, err := f.s.ListPins(ctx, f.alice.ID)
	must(t, err)
	if len(pins) != 1 || pins[0].Slug != "notes" {
		t.Fatalf("pins: %+v", pins)
	}
	must(t, f.s.ClearPin(ctx, f.alice.ID, app.App.ID))
	pins, err = f.s.ListPins(ctx, f.alice.ID)
	must(t, err)
	if len(pins) != 0 {
		t.Fatalf("pin not cleared: %+v", pins)
	}
	missing := "99999999-9999-9999-9999-999999999999"
	if err := f.s.SetPin(ctx, f.alice.ID, missing); status(err) != 404 {
		t.Fatalf("pin missing app: got %v want 404", err)
	}
}
