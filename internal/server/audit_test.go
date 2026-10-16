package server

import (
	"testing"
)

func TestAuditEndpointRequiresAdmin(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/workspaces/ws-a/audit", nil, nil); st != 403 {
		t.Fatalf("member audit: want 403, got %d", st)
	}
	admin := e.login("admin")
	var out map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit?event=auth.login&limit=5", nil, &out); st != 200 {
		t.Fatalf("admin audit: want 200, got %d", st)
	}
	if out["items"] == nil {
		t.Fatalf("expected items in response: %v", out)
	}
}

func TestAuditExportRequiresAdmin(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/workspaces/ws-a/audit/export?format=csv", nil, nil); st != 403 {
		t.Fatalf("member export: want 403, got %d", st)
	}
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit/export?format=csv", nil, nil); st != 200 {
		t.Fatalf("admin export: want 200, got %d", st)
	}
}
