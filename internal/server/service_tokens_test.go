package server

import (
	"testing"

	"github.com/flutics/flutics/internal/rbac"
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

func TestInstanceServiceTokenWorksAcrossWorkspaces(t *testing.T) {
	e := setup(t)
	owner := e.login("owner") // instance admin
	outsider := e.login("outsider")

	var created struct {
		Token        string `json:"token"`
		ServiceToken struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"service_token"`
	}
	if st := owner.do("POST", "/api/v1/admin/service-tokens", map[string]any{
		// config/export needs workspaces:read at the route (routes.go:98) plus
		// workspaces:update and groups:update inside the handler
		// (config_export.go:30-35), so the token must carry all three.
		"name": "ci-infra", "scopes": []string{rbac.WorkspacesRead, rbac.WorkspacesUpdate, rbac.GroupsUpdate},
	}, &created); st != 201 {
		t.Fatalf("create instance token: want 201, got %d", st)
	}
	if created.Token == "" || created.ServiceToken.ID == "" {
		t.Fatalf("create response missing token: %+v", created)
	}

	// Not a workspace admin: cannot manage instance tokens.
	if st := outsider.do("GET", "/api/v1/admin/service-tokens", nil, nil); st != 403 {
		t.Fatalf("outsider list: want 403, got %d", st)
	}

	// The instance token is unbound, so it must be usable in ws-a and ws-b.
	client := e.anon()
	client.bearer = created.Token
	for _, ws := range []string{"ws-a", "ws-b"} {
		if st := client.do("GET", "/api/v1/workspaces/"+ws+"/config/export", nil, nil); st != 200 {
			t.Fatalf("instance token export %s: want 200, got %d", ws, st)
		}
	}

	// It must not carry a scope it was not granted.
	if st := client.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 403 {
		t.Fatalf("instance token without apps:read: want 403, got %d", st)
	}

	// A workspace token must still be refused outside its own workspace.
	var wsToken struct {
		Token string `json:"token"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{
		"name": "ws-only", "scopes": []string{rbac.WorkspacesRead},
	}, &wsToken); st != 201 {
		t.Fatalf("create workspace token: want 201, got %d", st)
	}
	wsClient := e.anon()
	wsClient.bearer = wsToken.Token
	if st := wsClient.do("GET", "/api/v1/workspaces/ws-a/roles", nil, nil); st != 200 {
		t.Fatalf("workspace token own ws: want 200, got %d", st)
	}
	if st := wsClient.do("GET", "/api/v1/workspaces/ws-b/roles", nil, nil); st != 403 {
		t.Fatalf("workspace token other ws: want 403, got %d", st)
	}

	// Revoking an instance token stops it everywhere.
	if st := owner.do("DELETE", "/api/v1/admin/service-tokens/"+created.ServiceToken.ID, nil, nil); st != 200 {
		t.Fatalf("revoke: want 200, got %d", st)
	}
	if st := client.do("GET", "/api/v1/workspaces/ws-a/config/export", nil, nil); st != 401 {
		t.Fatalf("revoked instance token: want 401, got %d", st)
	}
}

// An instance service token must be able to apply instance scope, which is the
// whole reason it exists: one CI credential covering platform.yaml plus every
// tenant. A user can pass the InstanceAdmin check; a service token resolves to no
// user (p.UserID is empty), so before this it was refused outright with
// "service tokens require a workspace endpoint" and a directory apply could never
// run. The scope is the grant, and a workspace-bound token must not get it.
func TestInstanceServiceTokenAppliesInstanceScope(t *testing.T) {
	e := setup(t)
	owner := e.login("owner") // instance admin

	create := func(path string, scopes []string) string {
		t.Helper()
		var out struct {
			Token string `json:"token"`
		}
		if st := owner.do("POST", path, map[string]any{"name": "infra", "scopes": scopes}, &out); st != 201 {
			t.Fatalf("create token via %s: want 201, got %d", path, st)
		}
		return out.Token
	}

	// configApplyYAML declares roles, a group and settings, so the workspace
	// apply below needs the same perms the individual routes need.
	inst := e.anon()
	inst.bearer = create("/api/v1/admin/service-tokens", []string{
		rbac.InstanceAdmin, rbac.WorkspacesRead, rbac.WorkspacesUpdate,
		rbac.GroupsCreate, rbac.GroupsUpdate, rbac.AppsRead, rbac.AppsExecute,
	})

	// Instance scope: branding apply.
	var applied struct{ OK bool }
	if st := inst.do("POST", "/api/v1/admin/config/apply", map[string]any{
		"yaml": "apiVersion: flutics/v1\nbranding:\n  company_name: Acme\n", "dry_run": true,
	}, &applied); st != 200 || !applied.OK {
		t.Fatalf("instance token instance apply: want 200 ok, got %d %+v", st, applied)
	}
	// ...and a tenant document, in the same token.
	if st := inst.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{
		"yaml": configApplyYAML, "dry_run": true,
	}, &applied); st != 200 || !applied.OK {
		t.Fatalf("instance token workspace apply: want 200 ok, got %d %+v", st, applied)
	}

	// Without instance:admin the instance route stays closed, even instance-wide.
	plain := e.anon()
	plain.bearer = create("/api/v1/admin/service-tokens", []string{
		rbac.WorkspacesRead, rbac.WorkspacesUpdate,
		rbac.GroupsCreate, rbac.GroupsUpdate, rbac.AppsRead, rbac.AppsExecute,
	})
	if st := plain.do("POST", "/api/v1/admin/config/apply", map[string]any{
		"yaml": "apiVersion: flutics/v1\nbranding:\n  company_name: Acme\n", "dry_run": true,
	}, nil); st != 403 {
		t.Fatalf("instance token without instance:admin: want 403, got %d", st)
	}
	// It still works in every workspace. A settings-only document, so this asserts
	// the auth path rather than whether a fixture's members belong to ws-b.
	if st := plain.do("POST", "/api/v1/workspaces/ws-b/config/apply", map[string]any{
		"yaml":    "apiVersion: flutics/v1\nsettings:\n  sharing_enabled: true\n",
		"dry_run": true,
	}, nil); st != 200 {
		t.Fatalf("instance token other workspace: want 200, got %d", st)
	}

	// A workspace-bound token must never be allowed to hold instance:admin.
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{
		"name": "escalate", "scopes": []string{rbac.InstanceAdmin},
	}, nil); st != 400 {
		t.Fatalf("workspace token with instance:admin: want 400, got %d", st)
	}
}

func TestServiceTokenCannotRunAppCalls(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var created struct {
		Token string `json:"token"`
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{
		"name": "runner", "scopes": []string{rbac.AppsRead, rbac.AppsExecute},
	}, &created); st != 201 {
		t.Fatalf("create: want 201, got %d", st)
	}
	client := e.anon()
	client.bearer = created.Token
	for _, path := range []string{"actions/x", "queries/x"} {
		if st := client.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/"+path, map[string]any{}, nil); st != 403 {
			t.Fatalf("%s: want 403, got %d", path, st)
		}
	}
}
