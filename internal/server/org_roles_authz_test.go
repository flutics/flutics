package server

import "testing"

func TestOrgRolesMemberForbidden(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	if st := viewer.do("GET", "/api/v1/org/roles", nil, nil); st != 403 {
		t.Fatalf("viewer list org roles: %d want 403", st)
	}
}

func TestOrgRolesAdminCRUD(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/org/roles", nil, nil); st != 200 {
		t.Fatalf("admin list org roles: %d want 200", st)
	}
	var created map[string]any
	if st := admin.do("POST", "/api/v1/org/roles", map[string]any{
		"name":        "OrgSupport",
		"description": "org scoped",
		"permissions": []string{"apps:read"},
	}, &created); st != 201 {
		t.Fatalf("create org role: %d want 201", st)
	}
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("missing role id")
	}
	if st := admin.do("PATCH", "/api/v1/org/roles/"+id, map[string]any{
		"permissions": []string{"apps:read", "apps:execute"},
	}, nil); st != 200 {
		t.Fatalf("patch org role: %d want 200", st)
	}
	if st := admin.do("DELETE", "/api/v1/org/roles/"+id, nil, nil); st != 204 {
		t.Fatalf("delete org role: %d want 204", st)
	}
}
