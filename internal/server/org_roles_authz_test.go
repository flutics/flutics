package server

import (
	"context"
	"testing"
)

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

func TestOrgRoleAuditAndInUseDelete(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	admin := e.login("admin")
	auditN := func(action, name string) (n int) {
		must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from flutics.audit_events
			where action = $1 and target_id = $2 and details->>'scope' = 'org'`, action, name).Scan(&n))
		return n
	}
	var created map[string]any
	if st := admin.do("POST", "/api/v1/org/roles", map[string]any{"name": "AuditedRole", "permissions": []string{"apps:read"}}, &created); st != 201 {
		t.Fatalf("create: %d", st)
	}
	id := created["id"].(string)
	if st := admin.do("PATCH", "/api/v1/org/roles/"+id, map[string]any{"permissions": []string{"apps:read", "apps:execute"}}, nil); st != 200 {
		t.Fatalf("patch: %d", st)
	}

	// In use: bound to a user in a workspace -> 409 and the role survives.
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/users/"+e.users["viewer"].ID+"/roles", map[string]any{"roles": []string{id}}, nil); st != 200 {
		t.Fatalf("assign: %d", st)
	}
	var errBody map[string]any
	if st := admin.do("DELETE", "/api/v1/org/roles/"+id, nil, &errBody); st != 409 {
		t.Fatalf("delete in-use org role: %d want 409", st)
	}
	if auditN("role.delete", "AuditedRole") != 0 {
		t.Fatal("failed delete must not be audited")
	}

	// Unassigned -> delete succeeds.
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/users/"+e.users["viewer"].ID+"/roles", map[string]any{"roles": []string{}}, nil); st != 200 {
		t.Fatalf("unassign: %d", st)
	}
	if st := admin.do("DELETE", "/api/v1/org/roles/"+id, nil, nil); st != 204 {
		t.Fatalf("delete: %d want 204", st)
	}
	for _, a := range []string{"role.create", "role.update", "role.delete"} {
		if n := auditN(a, "AuditedRole"); n != 1 {
			t.Fatalf("%s audit rows = %d, want 1", a, n)
		}
	}
}
