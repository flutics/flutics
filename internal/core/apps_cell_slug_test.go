package core

import (
	"strings"
	"testing"
)

func TestCRMSlugAcrossOrgsAndWorkspaces(t *testing.T) {
	f := setup(t)
	wsA2, err := f.s.CreateWorkspace(ctx, f.org, "WS A2", "ws-a2", f.owner.ID)
	must(t, err)
	must(t, f.s.AddMember(ctx, wsA2.ID, f.alice.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, wsA2.ID, "user", f.alice.ID, []string{f.s.BuiltinRoleID(ctx, "Owner")}))
	must(t, f.s.AddMember(ctx, wsA2.ID, f.owner.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, wsA2.ID, "user", f.owner.ID, []string{f.s.BuiltinRoleID(ctx, "Builder")}))

	// Two workspaces in org A (ws-a, ws-a2) plus ws-b in the same org — slug crm in each.
	targets := []*Workspace{f.wsA, wsA2, f.wsB}
	ids := make([]string, len(targets))
	for i, ws := range targets {
		res, err := f.publish(t, ws, f.owner, crmWithSeed)
		must(t, err)
		ids[i] = res.App.ID
		wantSchema, err := AppSchemaName(res.App.ID)
		must(t, err)
		var gotSchema string
		must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, res.App.ID).Scan(&gotSchema))
		if gotSchema != wantSchema {
			t.Fatalf("ws %s schema: got %q want %q", ws.Slug, gotSchema, wantSchema)
		}
		ref, err := f.s.FindAppInWorkspace(ctx, WorkspaceID(ws.ID), "crm")
		must(t, err)
		if ref.ID != res.App.ID {
			t.Fatalf("FindAppInWorkspace %s: got app %s want %s", ws.Slug, ref.ID, res.App.ID)
		}
	}

	if ids[0] == ids[1] || ids[0] == ids[2] || ids[1] == ids[2] {
		t.Fatal("expected three distinct app ids")
	}

	resAgain, err := f.publish(t, f.wsA, f.owner, crmWithSeed)
	must(t, err)
	if resAgain.App.ID != ids[0] {
		t.Fatalf("second publish in same workspace should upgrade, got new id %s", resAgain.App.ID)
	}
}

func TestAppSchemaNameLength(t *testing.T) {
	id := newUUID()
	s, err := AppSchemaName(id)
	must(t, err)
	if len(s) != 36 || !strings.HasPrefix(s, "app_") {
		t.Fatalf("schema name: %q", s)
	}
}
