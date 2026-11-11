package server

import (
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/rbac"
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
apiVersion: meadow/v1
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
