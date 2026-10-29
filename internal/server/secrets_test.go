package server

import "testing"

func TestSecretsRBAC(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a/secrets"
	member := e.login("member")
	builder := e.login("builder")
	admin := e.login("admin")
	if st := member.do("PUT", base+"/billing", map[string]any{"value": "x"}, nil); st != 403 {
		t.Fatalf("member put secret: %d", st)
	}
	if st := member.do("GET", base, nil, nil); st != 403 {
		t.Fatalf("member list secrets: %d", st)
	}
	var list []any
	if st := builder.do("GET", base, nil, &list); st != 200 {
		t.Fatalf("builder list secrets: %d", st)
	}
	if st := admin.do("PUT", base+"/billing", map[string]any{"value": "sekret", "description": "billing"}, nil); st != 200 {
		t.Fatalf("admin put secret: %d", st)
	}
	if st := admin.do("DELETE", base+"/billing", nil, nil); st != 200 {
		t.Fatalf("admin delete secret: %d", st)
	}
}
