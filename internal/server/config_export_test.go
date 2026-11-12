package server

import (
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/configfile"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

type configExportResult struct {
	YAML     string   `json:"yaml"`
	Warnings []string `json:"warnings"`
}

func seedWorkspaceConfig(t *testing.T, e *env) *core.AdminConnectionInfo {
	t.Helper()
	roleID, err := e.svc.CreateRole(ctx, e.wsA.ID, "Support", "Handles customer cases", []string{rbac.AppsExecute, rbac.AppsRead})
	must(t, err)
	g, err := e.svc.CreateGroup(ctx, e.wsA.ID, "support", "Support team", "local", nil)
	must(t, err)
	must(t, e.svc.SetGroupMembers(ctx, e.wsA.ID, g.ID, []string{e.users["member"].ID}))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsA.ID, "group", g.ID, []string{roleID}))

	agent, err := e.svc.GetAgentSettings(ctx, e.wsA.ID)
	must(t, err)
	agent.Enabled = true
	agent.Writes = false
	agent.ConfirmDestructive = true
	agent.BudgetPerHour = 1200
	must(t, e.svc.SetAgentSettings(ctx, e.wsA.ID, agent))
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))

	conn, err := e.svc.CreateAdminConnection(ctx, e.users["owner"].ID, core.AdminConnectionInput{
		ConnectionInput: core.ConnectionInput{
			Name: "warehouse", Kind: "snowflake", Account: "acme-analytics",
			OAuthClientID: "client-123", OAuthClientSecret: "super-secret-value",
			DefaultRole: "ANALYST", DefaultWarehouse: "REPORTING_WH", Warehouses: []string{"REPORTING_WH"},
		},
		AuthMethod: "oauth_user", Availability: "all",
	})
	must(t, err)
	must(t, e.svc.EnableWorkspaceConnection(ctx, e.wsA.ID, e.users["owner"].ID, conn.ID, "wh", "support", []string{"ANALYST"}))
	return conn
}

func TestConfigExportRoundTripIsNoop(t *testing.T) {
	e := setup(t)
	seedWorkspaceConfig(t, e)
	owner := e.login("owner")
	base := "/api/v1/workspaces/ws-a"

	var exp configExportResult
	if st := owner.do("GET", base+"/config/export", nil, &exp); st != 200 || exp.YAML == "" {
		t.Fatalf("export: %d %+v", st, exp)
	}
	doc, err := configfile.Parse([]byte(exp.YAML))
	must(t, err)
	if doc.Workspace != "ws-a" {
		t.Fatalf("workspace: %q", doc.Workspace)
	}
	if doc.APIVersion != "meadow/v1" {
		t.Fatalf("apiVersion: %q", doc.APIVersion)
	}
	for _, r := range doc.Roles {
		if strings.EqualFold(r.Name, "Admin") {
			t.Fatal("built-in role exported")
		}
	}
	if len(exp.Warnings) == 0 || !strings.Contains(strings.Join(exp.Warnings, " "), "credentials") {
		t.Fatalf("connection warning missing: %+v", exp.Warnings)
	}

	var res applyResponse
	if st := owner.do("POST", base+"/config/apply", map[string]any{"yaml": exp.YAML}, &res); st != 200 || !res.OK {
		t.Fatalf("apply exported: %d %+v", st, res)
	}
	if len(res.Changes) == 0 {
		t.Fatal("expected exported items to be planned")
	}
	for _, c := range res.Changes {
		if c.Action != "noop" {
			t.Fatalf("export did not round-trip: %+v", res.Changes)
		}
	}
}

func TestConfigExportOmitsConnectionSecret(t *testing.T) {
	e := setup(t)
	seedWorkspaceConfig(t, e)
	owner := e.login("owner")

	var exp configExportResult
	if st := owner.do("GET", "/api/v1/workspaces/ws-a/config/export", nil, &exp); st != 200 {
		t.Fatalf("export: %d", st)
	}
	if strings.Contains(exp.YAML, "super-secret-value") {
		t.Fatal("export contains a connection secret")
	}
	if !strings.Contains(exp.YAML, "warehouse") {
		t.Fatalf("enabled connection missing: %s", exp.YAML)
	}
}

func TestConfigExportInstanceRoundTripIsNoop(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")

	var exp configExportResult
	if st := owner.do("GET", "/api/v1/admin/config/export", nil, &exp); st != 200 || exp.YAML == "" {
		t.Fatalf("instance export: %d %+v", st, exp)
	}
	doc, err := configfile.Parse([]byte(exp.YAML))
	must(t, err)
	if doc.Branding == nil {
		t.Fatal("branding missing")
	}

	var res applyResponse
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": exp.YAML}, &res); st != 200 || !res.OK {
		t.Fatalf("instance apply exported: %d %+v", st, res)
	}
	for _, c := range res.Changes {
		if c.Action != "noop" {
			t.Fatalf("instance export did not round-trip: %+v", res.Changes)
		}
	}
}

// Export bundles data gated by other permissions, so it must not be reachable by
// a caller who can only read the workspace.
func TestConfigExportRequiresBundledPermissions(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/ws-a"

	cases := []struct{ user, why string }{
		{"viewer", "viewer has no workspaces:update or groups:update"},
	}
	for _, tc := range cases {
		var out configExportResult
		if st := e.login(tc.user).do("GET", base+"/config/export", nil, &out); st != 403 {
			t.Fatalf("%s export: want 403 (%s), got %d", tc.user, tc.why, st)
		}
	}
}
