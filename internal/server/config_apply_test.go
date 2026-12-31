package server

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/configfile"
	"github.com/flutics/flutics/internal/rbac"
)

type applyResponse struct {
	OK      bool `json:"ok"`
	DryRun  bool `json:"dry_run"`
	Changes []struct {
		Kind   string `json:"kind"`
		Action string `json:"action"`
		Name   string `json:"name"`
		Detail string `json:"detail"`
	} `json:"changes"`
	Warnings []string `json:"warnings"`
}

const configApplyYAML = `
apiVersion: flutics/v1
roles:
  - name: Support
    description: Handles customer cases
    permissions: [apps:read, apps:execute]
groups:
  - name: support
    description: Support team
    roles: [Support]
    members: [member@t.test]
settings:
  agent:
    budget_per_hour: 1200
`

func TestConfigApplyPermissionsAndIdempotency(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"

	var viewerRes applyResponse
	if st := e.login("viewer").do("POST", base+"/config/apply", map[string]any{"yaml": configApplyYAML}, &viewerRes); st != 403 {
		t.Fatalf("viewer apply: want 403, got %d", st)
	}

	owner := e.login("owner")
	var res applyResponse
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": configApplyYAML}, &res); st != 200 || !res.OK {
		t.Fatalf("owner apply: %d %+v", st, res)
	}
	if len(res.Changes) == 0 {
		t.Fatal("expected changes")
	}

	var second applyResponse
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": configApplyYAML}, &second); st != 200 || !second.OK {
		t.Fatalf("second apply: %d %+v", st, second)
	}
	for _, c := range second.Changes {
		if c.Action != "noop" {
			t.Fatalf("second apply is not a noop: %+v", second.Changes)
		}
	}
}

func TestConfigApplyMalformedYAML(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	owner := e.login("owner")
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": "roles: ["}, nil); st != 400 {
		t.Fatalf("malformed YAML: want 400, got %d", st)
	}
}

func TestConfigApplyBuiltinChangeRejected(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	owner := e.login("owner")
	yaml := `
roles:
  - name: Admin
    permissions: [apps:read]
`
	var res applyResponse
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": yaml}, &res); st != 422 {
		t.Fatalf("built-in change: want 422, got %d", st)
	}
	var roles []map[string]any
	if st := owner.do("GET", base+"/roles", nil, &roles); st != 200 {
		t.Fatalf("list roles: %d", st)
	}
	for _, r := range roles {
		if r["name"] == "Admin" {
			perms, _ := r["permissions"].([]any)
			if len(perms) == 1 && perms[0] == "apps:read" {
				t.Fatal("built-in role was changed")
			}
		}
	}
}

func TestConfigApplyDryRunWritesNothing(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"
	owner := e.login("owner")
	yaml := `
roles:
  - name: DryRunRole
    permissions: [apps:read]
`
	var res applyResponse
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": yaml, "dry_run": true}, &res); st != 200 || !res.DryRun {
		t.Fatalf("dry run: %d %+v", st, res)
	}
	if len(res.Changes) == 0 || res.Changes[0].Action != "create" {
		t.Fatalf("dry run changes: %+v", res.Changes)
	}
	var roles []map[string]any
	if st := owner.do("GET", base+"/roles", nil, &roles); st != 200 {
		t.Fatalf("list roles: %d", st)
	}
	for _, r := range roles {
		if strings.EqualFold(r["name"].(string), "DryRunRole") {
			t.Fatal("dry run created a role")
		}
	}
}

// `apply` must not launder permissions: workspaces:update alone may not create
// groups, and a group referencing an unknown role is rejected instead of being
// silently skipped.
func TestConfigApplyRequiresPerActionPermissions(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"

	// A caller whose only role carries workspaces:update.
	if _, err := e.svc.CreateRole(ctx, e.wsA.ID, "ConfigOnly", "", []string{rbac.WorkspacesUpdate}); err != nil {
		t.Fatal(err)
	}
	roles, err := e.svc.ListRoles(ctx, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	var configOnly string
	for _, r := range roles {
		if r.Name == "ConfigOnly" {
			configOnly = r.ID
		}
	}
	if configOnly == "" {
		t.Fatal("role not created")
	}
	if err := e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", e.users["member"].ID, []string{configOnly}); err != nil {
		t.Fatal(err)
	}
	limited := e.login("member")

	// Settings-only file is allowed: workspaces:update covers it.
	var ok applyResponse
	if st := limited.do("POST", base+"/config/apply", map[string]any{"yaml": "settings:\n  sharing_enabled: true\n"}, &ok); st != 200 {
		t.Fatalf("settings apply with workspaces:update: want 200, got %d", st)
	}

	// Creating a group needs groups:create.
	var denied applyResponse
	if st := limited.do("POST", base+"/config/apply", map[string]any{"yaml": "groups:\n  - name: sneaky\n"}, &denied); st != 403 {
		t.Fatalf("group create without groups:create: want 403, got %d", st)
	}

	// Unknown role references are rejected, not ignored. The strict parser
	// rejects them first (400); the handler guard keeps a 422 for a reference
	// that only fails once the current roles are known.
	owner := e.login("owner")
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": "groups:\n  - name: ghost\n    roles: [Nope]\n"}, nil); st != 400 && st != 422 {
		t.Fatalf("unknown role in group: want 400 or 422, got %d", st)
	}
	var groups []map[string]any
	if st := owner.do("GET", base+"/groups", nil, &groups); st != 200 {
		t.Fatalf("list groups: %d", st)
	}
	for _, g := range groups {
		if g["name"] == "ghost" {
			t.Fatal("group with an unknown role was created")
		}
	}
}

// A partial file that touches an existing privileged group must not let a
// caller with only groups:update change its membership.
func TestConfigApplyExistingGroupEscalationBlocked(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"

	adminRole := e.svc.BuiltinRoleID(ctx, "Admin")
	g, err := e.svc.CreateGroup(ctx, e.wsA.ID, "admins", "", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetSubjectRoles(ctx, e.wsA.ID, "group", g.ID, []string{adminRole}); err != nil {
		t.Fatal(err)
	}

	// Caller limited to groups:update + workspaces:update (not Admin's perms).
	if _, err := e.svc.CreateRole(ctx, e.wsA.ID, "GroupClerk", "", []string{rbac.GroupsUpdate, rbac.WorkspacesUpdate}); err != nil {
		t.Fatal(err)
	}
	roles, err := e.svc.ListRoles(ctx, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	var clerk string
	for _, r := range roles {
		if r.Name == "GroupClerk" {
			clerk = r.ID
		}
	}
	if err := e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", e.users["member"].ID, []string{clerk}); err != nil {
		t.Fatal(err)
	}
	limited := e.login("member")

	// members-only edit of an existing Admin-bearing group: 403.
	if st := limited.do("POST", base+"/config/apply", map[string]any{"yaml": "groups:\n  - name: admins\n    members: [member@t.test]\n"}, nil); st != 403 {
		t.Fatalf("membership change on privileged group: want 403, got %d", st)
	}
	// A new group name needs groups:create; a caller that only has
	// groups:update cannot smuggle one in under a different name.
	if st := limited.do("POST", base+"/config/apply", map[string]any{"yaml": "groups:\n  - name: admins2\n    members: []\n"}, nil); st != 403 {
		t.Fatalf("create without groups:create: want 403, got %d", st)
	}
}

// A connection listed with the same alias but different restrictions is an
// update, and an omitted restriction key keeps the stored value.
func TestConfigApplyConnectionPresence(t *testing.T) {
	doc, err := configfile.Parse([]byte(`
connections:
  - name: warehouse
    alias: wh
  - name: other
    alias: ot
    require_group: support
`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Connections[0].RequireGroupSet || doc.Connections[0].AllowedRolesSet {
		t.Fatal("omitted restriction reported as present")
	}
	if !doc.Connections[1].RequireGroupSet {
		t.Fatal("explicit require_group reported as absent")
	}
}

// The CLI authenticates with a PAT, so apply must not be Session-only.
func TestConfigApplyAcceptsAPIToken(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")

	var tok struct{ Token string }
	if st := owner.do("POST", "/api/v1/me/tokens", map[string]any{"name": "cli", "workspace": "ws-a", "scopes": []string{"*"}}, &tok); st != 201 {
		t.Fatalf("create token: %d", st)
	}

	pat := e.anon()
	pat.bearer, pat.origin = tok.Token, ""
	var res applyResponse
	if st := pat.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": configApplyYAML, "dry_run": true}, &res); st != 200 || !res.OK {
		t.Fatalf("pat apply: want 200, got %d %+v", st, res)
	}
	if !res.DryRun || len(res.Changes) == 0 {
		t.Fatalf("pat dry-run: %+v", res)
	}

	// Instance branding uses the same auth path.
	var inst struct{ OK bool }
	if st := pat.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": "apiVersion: flutics/v1\nbranding:\n  company_name: Acme\n", "dry_run": true}, &inst); st != 200 {
		t.Fatalf("instance apply with pat: want 200, got %d", st)
	}
}

func TestServiceTokenAppliesUnchangedGroupWithoutGroupsUpdate(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": configApplyYAML}, nil); st != 200 {
		t.Fatalf("seed support group: %d", st)
	}
	var out struct {
		Token string `json:"token"`
	}
	scopes := []string{rbac.WorkspacesRead, rbac.WorkspacesUpdate, rbac.AppsRead, rbac.AppsExecute}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{"name": "no-groups-update", "scopes": scopes}, &out); st != 201 {
		t.Fatalf("create token: %d", st)
	}
	unchangedYAML := `apiVersion: flutics/v1
groups:
  - name: support
`
	token := e.anon()
	token.bearer = out.Token
	if st := token.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": unchangedYAML}, nil); st != 200 {
		t.Fatalf("unchanged support group: want 200, got %d", st)
	}
	changedYAML := `apiVersion: flutics/v1
groups:
  - name: support
    description: drift
`
	if st := token.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": changedYAML}, nil); st != 403 {
		t.Fatalf("changed support group: want 403, got %d", st)
	}
}

func TestConfigApplyChecksStoredRolePermissions(t *testing.T) {
	e := setup(t)
	var out struct {
		Token string `json:"token"`
	}
	scopes := []string{rbac.WorkspacesUpdate, rbac.GroupsCreate, rbac.GroupsUpdate}
	if st := e.login("owner").do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{"name": "groups", "scopes": scopes}, &out); st != 201 {
		t.Fatalf("create token: %d", st)
	}
	token := e.anon()
	token.bearer = out.Token
	doc := `apiVersion: flutics/v1
roles:
  - name: Admin
groups:
  - name: by-name-only
    roles: [Admin]
`
	for _, dryRun := range []bool{true, false} {
		if st := token.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": doc, "dry_run": dryRun}, nil); st != 403 {
			t.Fatalf("role listed by name only, dry_run=%v: want 403, got %d", dryRun, st)
		}
	}
}

func TestServiceTokenScopesConfigApply(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")

	create := func(name string, scopes []string) string {
		t.Helper()
		var out struct {
			Token string `json:"token"`
		}
		if st := owner.do("POST", "/api/v1/workspaces/ws-a/service-tokens", map[string]any{"name": name, "scopes": scopes}, &out); st != 201 {
			t.Fatalf("create service token %s: %d", name, st)
		}
		if out.Token == "" {
			t.Fatalf("create service token %s returned no raw token", name)
		}
		return out.Token
	}

	// configApplyYAML declares roles, a group and settings, so apply needs the
	// same permissions the individual routes need. workspaces:update alone is
	// not enough, and must not be: apply is not a permission-laundering path.
	narrow := e.anon()
	narrow.bearer = create("infra-narrow", []string{rbac.WorkspacesRead, rbac.WorkspacesUpdate})
	if st := narrow.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": configApplyYAML}, nil); st != 403 {
		t.Fatalf("workspaces:update without groups perms: want 403, got %d", st)
	}

	apply := e.anon()
	apply.bearer = create("infra-ci", []string{rbac.WorkspacesRead, rbac.WorkspacesUpdate, rbac.GroupsCreate, rbac.GroupsUpdate, rbac.AppsRead, rbac.AppsExecute})
	var res applyResponse
	if st := apply.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": configApplyYAML}, &res); st != 200 || !res.OK {
		t.Fatalf("scoped service token apply: want 200, got %d %+v", st, res)
	}
	if st := apply.do("POST", "/api/v1/workspaces/ws-b/config/apply", map[string]any{"yaml": configApplyYAML}, nil); st != 403 {
		t.Fatalf("service token on another workspace: want 403, got %d", st)
	}

	readOnly := e.anon()
	readOnly.bearer = create("infra-readonly", []string{rbac.WorkspacesRead, rbac.GroupsCreate, rbac.GroupsUpdate})
	if st := readOnly.do("POST", "/api/v1/workspaces/ws-a/config/apply", map[string]any{"yaml": configApplyYAML, "dry_run": true}, nil); st != 403 {
		t.Fatalf("service token without workspaces:update: want 403, got %d", st)
	}
}

// The MCP endpoint runs the client inside the server process: a file that names
// a server variable must not be filled from the server's environment.
func TestMCPApplyConfigNeverSendsServerEnv(t *testing.T) {
	e := setup(t)
	t.Setenv("SERVER_ONLY_VAR", "placeholder-server-value")
	owner := e.login("owner")
	if st := owner.do("PUT", "/api/v1/workspaces/ws-a/agent/settings", map[string]any{"enabled": true, "writes": true}, nil); st != 200 {
		t.Fatalf("agent settings: %d", st)
	}
	var tok struct{ Token string }
	if st := owner.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp", "workspace": "ws-a", "scopes": []string{"*"}}, &tok); st != 201 {
		t.Fatalf("token: %d", st)
	}
	yaml := "apiVersion: flutics/v1\nsecrets:\n  - name: copied\n    value: { from_env: SERVER_ONLY_VAR }\n"
	text, isErr := mcpCallTool(t, e, tok.Token, "apply_config", map[string]any{"workspace": "ws-a", "yaml": yaml})
	if !isErr || !strings.Contains(text, "SERVER_ONLY_VAR is not allowed in config files") {
		t.Fatalf("want refusal, got isErr=%v %s", isErr, text)
	}
}
