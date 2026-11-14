package server

import (
	"testing"
)

func Test_filtered_userList(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	member := e.login("member")
	var rows []map[string]any
	if st := member.do("GET", base+"/users", nil, &rows); st != 200 {
		t.Fatalf("member list users: %d", st)
	}
	if len(rows) == 0 {
		t.Fatal("expected users")
	}
	for _, u := range rows {
		for _, bad := range []string{"email", "roles", "groups", "source", "external_id", "status", "created_at"} {
			if _, ok := u[bad]; ok {
				t.Fatalf("member user has %s: %v", bad, u)
			}
		}
		if u["id"] == nil || u["name"] == nil {
			t.Fatalf("missing id/name: %v", u)
		}
	}
	admin := e.login("admin")
	var full []map[string]any
	if st := admin.do("GET", base+"/users", nil, &full); st != 200 {
		t.Fatalf("admin list users: %d", st)
	}
	if full[0]["email"] == nil {
		t.Fatalf("admin should see email: %v", full[0])
	}
}

func Test_filtered_groupList(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	member := e.login("member")
	var rows []map[string]any
	if st := member.do("GET", base+"/groups", nil, &rows); st != 200 {
		t.Fatalf("member list groups: %d", st)
	}
	for _, g := range rows {
		for _, bad := range []string{"members", "roles", "description", "source", "external_id", "workspace_id"} {
			if _, ok := g[bad]; ok {
				t.Fatalf("member group has %s: %v", bad, g)
			}
		}
	}
	admin := e.login("admin")
	var full []map[string]any
	if st := admin.do("GET", base+"/groups", nil, &full); st != 200 {
		t.Fatalf("admin list groups: %d", st)
	}
	if len(full) > 0 && full[0]["members"] == nil {
		t.Fatalf("admin should see members: %v", full[0])
	}
}

func Test_filtered_roleList(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	member := e.login("member")
	var rows []map[string]any
	if st := member.do("GET", base+"/roles", nil, &rows); st != 200 {
		t.Fatalf("member list roles: %d", st)
	}
	for _, r := range rows {
		if _, ok := r["permissions"]; ok {
			t.Fatalf("member role has permissions: %v", r)
		}
	}
	admin := e.login("admin")
	var full []map[string]any
	if st := admin.do("GET", base+"/roles", nil, &full); st != 200 {
		t.Fatalf("admin list roles: %d", st)
	}
	if full[0]["permissions"] == nil {
		t.Fatalf("admin should see permissions: %v", full[0])
	}
}

func Test_filtered_connectionsList(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	member := e.login("member")
	var rows []map[string]any
	if st := member.do("GET", base+"/connections", nil, &rows); st != 200 {
		t.Fatalf("member list connections: %d", st)
	}
	for _, x := range rows {
		for _, bad := range []string{"account", "oauth_client_id", "used_by", "default_role", "auth_method", "require_group", "allowed_roles"} {
			if _, ok := x[bad]; ok {
				t.Fatalf("member connection has %s: %v", bad, x)
			}
		}
	}
	admin := e.login("admin")
	var full []map[string]any
	if st := admin.do("GET", base+"/connections", nil, &full); st != 200 {
		t.Fatalf("admin list connections: %d", st)
	}
	// Empty list is fine; admin path still works.
	_ = full
}
