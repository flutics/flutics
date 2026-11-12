package configfile

import (
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	doc, err := Parse([]byte(`
apiVersion: meadow/v1
workspace: main
roles:
  - name: Support
    description: Handles customer cases
    permissions: [apps:read, apps:execute]
groups:
  - name: support
    description: Support team
    roles: [Support, Admin]
    members: [ana@example.com]
settings:
  agent:
    enabled: true
    writes: false
    confirm_destructive: true
    budget_per_hour: 1200
  sharing_enabled: false
connections:
  - name: warehouse_prod
    alias: wh_prod
    require_group: support
    allowed_roles: [ANALYST]
    enabled: true
`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Workspace != "main" || len(doc.Roles) != 1 || len(doc.Groups) != 1 || len(doc.Connections) != 1 {
		t.Fatalf("doc: %+v", doc)
	}
	if doc.Settings == nil || doc.Settings.Agent == nil || doc.Settings.Agent.BudgetPerHour == nil || *doc.Settings.Agent.BudgetPerHour != 1200 {
		t.Fatalf("settings: %+v", doc.Settings)
	}
}

func TestParseUnknownFieldHasPath(t *testing.T) {
	_, err := Parse([]byte(`
groups:
  - name: support
    rols: [Admin]
`))
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "groups[0].rols") || !strings.Contains(err.Error(), "field rols not found") {
		t.Fatalf("error: %v", err)
	}
}

func TestParseRejectsUnknownPermission(t *testing.T) {
	_, err := Parse([]byte(`
roles:
  - name: Support
    permissions: [apps:fly]
`))
	if err == nil || !strings.Contains(err.Error(), "unknown permission") {
		t.Fatalf("error: %v", err)
	}
}

func TestParseRejectsUnknownGroupRole(t *testing.T) {
	_, err := Parse([]byte(`
groups:
  - name: support
    roles: [Nope]
`))
	if err == nil || !strings.Contains(err.Error(), "unknown role") {
		t.Fatalf("error: %v", err)
	}
}

func TestParseRejectsBadConnectionAlias(t *testing.T) {
	_, err := Parse([]byte(`
connections:
  - name: warehouse
    alias: Bad-Alias
`))
	if err == nil || !strings.Contains(err.Error(), "alias") {
		t.Fatalf("error: %v", err)
	}
}

// A partial file must not be read as "clear everything": absent keys stay
// absent so the reconcile leaves stored values alone.
func TestParsePresenceOfKeys(t *testing.T) {
	doc, err := Parse([]byte(`
roles:
  - name: Partial
  - name: Cleared
    permissions: []
groups:
  - name: partial
  - name: cleared
    roles: []
    members: []
`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Roles[0].PermissionsSet {
		t.Fatal("roles[0]: absent permissions reported as present")
	}
	if !doc.Roles[1].PermissionsSet {
		t.Fatal("roles[1]: explicit empty permissions reported as absent")
	}
	if doc.Groups[0].RolesSet || doc.Groups[0].MembersSet {
		t.Fatal("groups[0]: absent roles/members reported as present")
	}
	if !doc.Groups[1].RolesSet || !doc.Groups[1].MembersSet {
		t.Fatal("groups[1]: explicit empty roles/members reported as absent")
	}
}
