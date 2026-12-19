package server

import (
	"testing"

	"github.com/flutics/flutics/internal/core"
)

func TestSCIMCreateGroupLinksExistingLocalGroup(t *testing.T) {
	e := setup(t)
	local, err := e.svc.CreateGroup(ctx, e.wsA.ID, "Warehouse", "Stock team", "local", nil)
	must(t, err)
	builder := e.svc.BuiltinRoleID(ctx, "Builder")
	must(t, e.svc.SetSubjectRoles(ctx, e.wsA.ID, "group", local.ID, []string{builder}))

	admin := e.login("owner")
	var tk struct{ Token string }
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &tk); st != 201 {
		t.Fatalf("scim token: %d", st)
	}
	var u map[string]any
	if st := e.scim(tk.Token, "POST", "/Users", map[string]any{
		"schemas": []string{scimUser}, "userName": "picker@t.test", "externalId": "u-picker",
		"name":   map[string]string{"givenName": "Pat", "familyName": "Picker"},
		"emails": []map[string]any{{"value": "picker@t.test", "primary": true}}, "active": true,
	}, &u); st != 201 {
		t.Fatalf("create user: %d %v", st, u)
	}
	uid := u["id"].(string)

	var g map[string]any
	if st := e.scim(tk.Token, "POST", "/Groups", map[string]any{
		"displayName": "warehouse", "externalId": "wh-scim",
		"members": []map[string]string{{"value": uid}},
	}, &g); st != 201 {
		t.Fatalf("create group: %d %v", st, g)
	}
	if g["id"].(string) != local.ID {
		t.Fatalf("want same group id %s, got %s", local.ID, g["id"])
	}
	if g["externalId"] != "wh-scim" {
		t.Fatalf("externalId: %v", g["externalId"])
	}
	members := g["members"].([]any)
	if len(members) != 1 || members[0].(map[string]any)["value"] != uid {
		t.Fatalf("members: %v", g["members"])
	}

	// Re-POST without externalId keeps the linked group's key.
	var g2 map[string]any
	if st := e.scim(tk.Token, "POST", "/Groups", map[string]any{
		"displayName": "Warehouse", "members": []map[string]string{{"value": uid}},
	}, &g2); st != 201 || g2["id"] != local.ID || g2["externalId"] != "wh-scim" {
		t.Fatalf("re-post: %d %v", st, g2)
	}

	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.groups where workspace_id = $1 and slug = $2`,
		e.wsA.ID, core.Slugify("Warehouse")).Scan(&n))
	if n != 1 {
		t.Fatalf("group count: %d", n)
	}
	gs, _ := e.svc.ListGroups(ctx, e.wsA.ID)
	var linked *core.Group
	for _, x := range gs {
		if x.ID == local.ID {
			linked = x
			break
		}
	}
	if linked == nil || linked.Source != "scim" || linked.ExternalID == nil || *linked.ExternalID != "wh-scim" {
		t.Fatalf("linked group %+v", linked)
	}
	if len(linked.Roles) != 1 || linked.Roles[0].ID != builder {
		t.Fatalf("role bindings: %+v", linked.Roles)
	}
	if linked.Description != "Stock team" || linked.Name != "Warehouse" {
		t.Fatalf("group identity changed: %+v", linked)
	}
}
