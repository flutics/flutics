package server

import "testing"

func TestOrgGroupsMemberForbidden(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	if st := viewer.do("GET", "/api/v1/org/groups", nil, nil); st != 403 {
		t.Fatalf("viewer list org groups: %d want 403", st)
	}
}

func TestOrgGroupsAdminList(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/org/groups", nil, nil); st != 200 {
		t.Fatalf("admin list org groups: %d want 200", st)
	}
}
