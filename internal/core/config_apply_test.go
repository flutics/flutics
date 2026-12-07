package core

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/configfile"
)

func parseConfig(t *testing.T, src string) *configfile.Document {
	t.Helper()
	doc, err := configfile.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func changeFor(changes []Change, kind, name string) *Change {
	for i := range changes {
		if changes[i].Kind == kind && strings.EqualFold(changes[i].Name, name) {
			return &changes[i]
		}
	}
	return nil
}

func TestApplyWorkspaceConfigIdempotent(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, `
apiVersion: flutics/v1
roles:
  - name: Support
    description: Handles customer cases
    permissions: [apps:read, apps:execute]
groups:
  - name: support
    description: Support team
    roles: [Support]
    members: [alice@t.test]
settings:
  agent:
    budget_per_hour: 1200
`)
	first, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	if !first.OK || len(first.Changes) == 0 {
		t.Fatalf("first apply: %+v", first)
	}
	if c := changeFor(first.Changes, "role", "Support"); c == nil || c.Action != "create" {
		t.Fatalf("role change: %+v", first.Changes)
	}
	if c := changeFor(first.Changes, "group", "support"); c == nil || c.Action != "create" {
		t.Fatalf("group change: %+v", first.Changes)
	}

	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	var supportID string
	for _, r := range roles {
		if r.Name == "Support" {
			supportID = r.ID
		}
	}
	if supportID == "" {
		t.Fatal("role Support not created")
	}
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	var g *Group
	for _, x := range groups {
		if x.Name == "support" {
			g = x
		}
	}
	if g == nil || len(g.Members) != 1 || g.Members[0].Name != "alice" {
		t.Fatalf("group members: %+v", g)
	}
	if len(g.Roles) != 1 || g.Roles[0].Name != "Support" {
		t.Fatalf("group roles: %+v", g.Roles)
	}
	agent, err := f.s.GetAgentSettings(ctx, f.wsA.ID)
	must(t, err)
	if agent.BudgetPerHour != 1200 {
		t.Fatalf("budget: %d", agent.BudgetPerHour)
	}

	second, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	for _, c := range second.Changes {
		if c.Action != "noop" {
			t.Fatalf("second apply is not a noop: %+v", second.Changes)
		}
	}
}

// Custom roles are org-wide (migration 0061): a workspace config may create them
// but must refuse, before writing anything, to change an existing one.
func TestApplyWorkspaceConfigRejectsOrgRoleChange(t *testing.T) {
	f := setup(t)
	id, err := f.s.CreateRole(ctx, f.wsA.ID, "Support", "old", []string{"apps:read"})
	must(t, err)
	doc := parseConfig(t, `
roles:
  - name: Support
    description: new
    permissions: [apps:read, apps:execute]
`)
	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false); statusOf(err) != 422 {
		t.Fatalf("want 422, got %v", err)
	}
	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	for _, r := range roles {
		if r.ID == id {
			if r.Description != "old" || !sameStringSet(r.Permissions, []string{"apps:read"}) {
				t.Fatalf("role changed despite rejection: %+v", r)
			}
			return
		}
	}
	t.Fatal("role not found")
}

func TestApplyWorkspaceConfigGroupMembers(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, `
groups:
  - name: analysts
    members: [alice@t.test]
`)
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)

	unknown := parseConfig(t, `
groups:
  - name: ghosts
    members: [ghost@t.test]
`)
	_, err = f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, unknown, false)
	if status(err) != 422 {
		t.Fatalf("unknown member: want 422, got %v", err)
	}
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	for _, g := range groups {
		if g.Name == "ghosts" {
			t.Fatal("group with unknown member was created")
		}
	}
}

func TestApplySCIMGroupPlanBlocksMemberDrift(t *testing.T) {
	f := setup(t)
	g, err := f.s.CreateGroup(ctx, f.wsA.ID, "directory-support", "", "scim", nil)
	must(t, err)
	must(t, f.s.SetGroupMembers(ctx, f.wsA.ID, g.ID, []string{f.alice.ID}))
	doc := parseConfig(t, `
groups:
  - name: directory-support
    members: [bob@t.test]
`)

	plan, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, true)
	must(t, err)
	change := changeFor(plan.Changes, "group", "directory-support")
	if change == nil || change.Action != "blocked" {
		t.Fatalf("SCIM membership drift should be blocked: %+v", plan.Changes)
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "managed by SCIM") {
		t.Fatalf("SCIM warning: %+v", plan.Warnings)
	}

	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false); status(err) != 422 {
		t.Fatalf("apply must retain the SCIM 422, got %v", err)
	}
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	for _, current := range groups {
		if current.ID == g.ID && (len(current.Members) != 1 || current.Members[0].ID != f.alice.ID) {
			t.Fatalf("blocked plan/apply changed SCIM membership: %+v", current.Members)
		}
	}
}

func TestApplyWorkspaceConfigRejectsBuiltinChange(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, `
roles:
  - name: Admin
    permissions: [apps:read]
`)
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	if status(err) != 422 {
		t.Fatalf("builtin change: want 422, got %v", err)
	}
	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	for _, r := range roles {
		if r.Name == "Admin" && len(r.Permissions) == 1 && r.Permissions[0] == "apps:read" {
			t.Fatal("built-in role was changed")
		}
	}
}

func TestApplyWorkspaceConfigDryRunWritesNothing(t *testing.T) {
	f := setup(t)
	before, err := f.s.GetAgentSettings(ctx, f.wsA.ID)
	must(t, err)
	doc := parseConfig(t, `
roles:
  - name: DryRunRole
    permissions: [apps:read]
settings:
  agent:
    budget_per_hour: 900
`)
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, true)
	must(t, err)
	if !res.DryRun || len(res.Changes) == 0 {
		t.Fatalf("dry run: %+v", res)
	}
	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	for _, r := range roles {
		if r.Name == "DryRunRole" {
			t.Fatal("dry run created a role")
		}
	}
	after, err := f.s.GetAgentSettings(ctx, f.wsA.ID)
	must(t, err)
	if after.BudgetPerHour != before.BudgetPerHour {
		t.Fatalf("dry run changed budget: %d -> %d", before.BudgetPerHour, after.BudgetPerHour)
	}
}

// A partial file must not wipe stored values: an absent key keeps them, an
// explicit empty list clears them.
func TestApplyWorkspaceConfigPartialKeepsValues(t *testing.T) {
	f := setup(t)
	full := parseConfig(t, `
roles:
  - name: Support
    permissions: [apps:read, apps:execute]
groups:
  - name: analysts
    roles: [Member]
    members: [alice@t.test]
`)
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, full, false)
	must(t, err)

	partial := parseConfig(t, `
roles:
  - name: Support
groups:
  - name: analysts
    description: also still here
`)
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, partial, false)
	must(t, err)
	for _, c := range res.Changes {
		if c.Kind == "settings" {
			t.Fatalf("unexpected setting change: %+v", c)
		}
	}

	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	found := false
	for _, r := range roles {
		if r.Name == "Support" {
			found = true
			if !sameStringSet(r.Permissions, []string{"apps:read", "apps:execute"}) {
				t.Fatalf("absent permissions wiped the role: %+v", r.Permissions)
			}
		}
	}
	if !found {
		t.Fatal("role Support disappeared")
	}
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	found = false
	for _, g := range groups {
		if g.Name != "analysts" {
			continue
		}
		found = true
		if len(g.Members) != 1 || len(g.Roles) != 1 {
			t.Fatalf("absent keys wiped the group: members=%+v roles=%+v", g.Members, g.Roles)
		}
	}
	if !found {
		t.Fatal("group analysts disappeared")
	}

	cleared := parseConfig(t, `
groups:
  - name: analysts
    roles: []
    members: []
`)
	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, cleared, false); err != nil {
		t.Fatal(err)
	}
	groups, err = f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	found = false
	for _, g := range groups {
		if g.Name != "analysts" {
			continue
		}
		found = true
		if len(g.Members) != 0 || len(g.Roles) != 0 {
			t.Fatalf("explicit empty list did not clear: members=%+v roles=%+v", g.Members, g.Roles)
		}
	}
	if !found {
		t.Fatal("group analysts disappeared before the clearing assertion")
	}
}

// An apply that lists an enabled connection with only name+alias must keep the
// stored require_group/allowed_roles instead of clearing them, and a genuine
// restriction change must be planned as an update.
func TestApplyWorkspaceConfigConnectionPresence(t *testing.T) {
	f := setup(t)
	if _, err := f.s.CreateGroup(ctx, f.wsA.ID, "analysts", "", "local", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CreateGroup(ctx, f.wsA.ID, "support", "", "local", nil); err != nil {
		t.Fatal(err)
	}
	var connID, wsID string
	must(t, f.s.DB.QueryRow(ctx, `insert into flutics.connections(name, kind, account, auth_method, availability)
		values ('warehouse','snowflake','acct','oauth_user','all') returning id`).Scan(&connID))
	if err := f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, connID, "wh_prod", "analysts", []string{"ANALYST"}); err != nil {
		t.Fatal(err)
	}

	partial := parseConfig(t, "connections:\n  - name: warehouse\n    alias: wh_prod\n")
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, partial, false)
	must(t, err)
	if c := changeFor(res.Changes, "connection", "warehouse"); c == nil || c.Action != "noop" {
		t.Fatalf("partial apply changed an already-correct connection: %+v", res.Changes)
	}
	if err := f.s.DB.QueryRow(ctx, `select workspace_id::text from flutics.workspace_connections where connection_id = $1`, connID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	var reqGroup string
	var roles []string
	if err := f.s.DB.QueryRow(ctx, `select require_group, allowed_roles from flutics.workspace_connections where connection_id = $1`, connID).Scan(&reqGroup, &roles); err != nil {
		t.Fatal(err)
	}
	if reqGroup != "analysts" || !sameStringSet(roles, []string{"ANALYST"}) {
		t.Fatalf("absent keys cleared the restrictions: %q %v", reqGroup, roles)
	}

	changed := parseConfig(t, "connections:\n  - name: warehouse\n    alias: wh_prod\n    require_group: support\n")
	res, err = f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, changed, false)
	must(t, err)
	if c := changeFor(res.Changes, "connection", "warehouse"); c == nil || c.Action != "update" {
		t.Fatalf("restriction change not planned as update: %+v", res.Changes)
	}
	if err := f.s.DB.QueryRow(ctx, `select require_group, allowed_roles from flutics.workspace_connections where connection_id = $1`, connID).Scan(&reqGroup, &roles); err != nil {
		t.Fatal(err)
	}
	if reqGroup != "support" || !sameStringSet(roles, []string{"ANALYST"}) {
		t.Fatalf("apply wrote the wrong restrictions: %q %v", reqGroup, roles)
	}
}

// A hand-written partial file that omits description must not blank the stored
// text, and an explicit description must still be applied.
func TestApplyWorkspaceConfigDescriptionPresence(t *testing.T) {
	f := setup(t)
	full := parseConfig(t, `
roles:
  - name: Support
    description: Handles cases
    permissions: [apps:read]
groups:
  - name: analysts
    description: Data team
`)
	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, full, false); err != nil {
		t.Fatal(err)
	}

	partial := parseConfig(t, `
roles:
  - name: Support
groups:
  - name: analysts
`)
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, partial, false)
	must(t, err)
	for _, c := range res.Changes {
		if c.Action != "noop" {
			t.Fatalf("absent description planned a change: %+v", c)
		}
	}
	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	for _, r := range roles {
		if r.Name == "Support" && r.Description != "Handles cases" {
			t.Fatalf("absent description wiped the role: %q", r.Description)
		}
	}
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	for _, g := range groups {
		if g.Name == "analysts" && g.Description != "Data team" {
			t.Fatalf("absent description wiped the group: %q", g.Description)
		}
	}

	// An explicit value still wins.
	changed := parseConfig(t, `
groups:
  - name: analysts
    description: Renamed team
`)
	if _, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, changed, false); err != nil {
		t.Fatal(err)
	}
	groups, err = f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	for _, g := range groups {
		if g.Name == "analysts" && g.Description != "Renamed team" {
			t.Fatalf("explicit description not applied: %q", g.Description)
		}
	}
}
