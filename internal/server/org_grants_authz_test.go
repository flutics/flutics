package server

import "testing"

func TestOrgGrantsMemberForbidden(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	if st := viewer.do("GET", "/api/v1/org/grants", nil, nil); st != 403 {
		t.Fatalf("viewer list org grants: %d want 403", st)
	}
	if st := viewer.do("PUT", "/api/v1/org/grants", map[string]any{
		"scope_type": "org", "subject_type": "user", "subject_id": e.users["viewer"].ID, "role_ids": []string{},
	}, nil); st != 403 {
		t.Fatalf("viewer put org grants: %d want 403", st)
	}
}

func TestOrgGrantsAdminListPut(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/org/grants", nil, nil); st != 200 {
		t.Fatalf("list: %d", st)
	}
	role := e.svc.BuiltinRoleID(ctx, "Viewer")
	if st := admin.do("PUT", "/api/v1/org/grants", map[string]any{
		"scope_type":   "workspace",
		"scope_id":     e.wsA.ID,
		"subject_type": "user",
		"subject_id":   e.users["viewer"].ID,
		"role_ids":     []string{role},
	}, nil); st != 200 {
		t.Fatalf("put: %d", st)
	}
	owner := e.svc.BuiltinRoleID(ctx, "Owner")
	if st := admin.do("PUT", "/api/v1/org/grants", map[string]any{
		"scope_type":   "workspace",
		"scope_id":     e.wsA.ID,
		"subject_type": "user",
		"subject_id":   e.users["viewer"].ID,
		"role_ids":     []string{owner},
	}, nil); st != 403 {
		t.Fatalf("admin assign owner: %d want 403", st)
	}
}
