package server

import (
	"testing"

	"github.com/meadow-platform/meadow/internal/rbac"
)

func TestServiceTokenManagementAndRevocation(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	viewer := e.login("viewer")

	var created struct {
		Token        string `json:"token"`
		ServiceToken struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
		} `json:"service_token"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{
		"name": "deploy", "scopes": []string{rbac.WorkspacesRead, rbac.WorkspacesUpdate},
	}, &created); st != 201 {
		t.Fatalf("create: want 201, got %d", st)
	}
	if created.Token == "" || created.ServiceToken.ID == "" || created.ServiceToken.Name != "deploy" {
		t.Fatalf("create response missing token metadata: %+v", created)
	}
	if st := viewer.do("GET", "/api/v1/workspaces/ws-a/service-tokens", nil, nil); st != 403 {
		t.Fatalf("viewer list: want 403, got %d", st)
	}
	var listed []struct {
		ID     string   `json:"id"`
		Scopes []string `json:"scopes"`
	}
	if st := owner.do("GET", "/api/v1/workspaces/ws-a/service-tokens", nil, &listed); st != 200 {
		t.Fatalf("list: want 200, got %d", st)
	}
	if len(listed) != 1 || listed[0].ID != created.ServiceToken.ID || len(listed[0].Scopes) != 2 {
		t.Fatalf("unexpected service-token list: %+v", listed)
	}
	if st := owner.do("DELETE", "/api/v1/workspaces/ws-a/service-tokens/"+created.ServiceToken.ID, nil, nil); st != 200 {
		t.Fatalf("revoke: want 200, got %d", st)
	}
	client := e.anon()
	client.bearer = created.Token
	if st := client.do("GET", "/api/v1/workspaces/ws-a/config/export", nil, nil); st != 401 {
		t.Fatalf("revoked token: want 401, got %d", st)
	}
}
