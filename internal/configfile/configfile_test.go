package configfile

import (
	"strings"
	"testing"
)

func TestParseValid(t *testing.T) {
	doc, err := Parse([]byte(`
apiVersion: flutics/v1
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

func TestParseIdentity(t *testing.T) {
	doc, err := Parse([]byte(`
apiVersion: flutics/v1
identity:
  oidc:
    issuer: https://idp.example.com/
    client_id: flutics
    client_secret:
      from_env: FLUTICS_OIDC_CLIENT_SECRET
    enabled: true
    jit: false
    require_sso: true
    groups_claim: groups
  sso_email_domains: example.com, subsidiary.example.com
  mappings:
    - group: eng
      workspace: main
      role: Builder
`))
	if err != nil {
		t.Fatal(err)
	}
	id := doc.Identity
	if id == nil || id.OIDC == nil {
		t.Fatalf("identity = %+v", id)
	}
	if id.OIDC.Issuer == nil || *id.OIDC.Issuer != "https://idp.example.com/" {
		t.Fatalf("issuer = %v", id.OIDC.Issuer)
	}
	if id.OIDC.ClientSecret == nil || id.OIDC.ClientSecret.FromEnv != "FLUTICS_OIDC_CLIENT_SECRET" {
		t.Fatalf("secret = %+v", id.OIDC.ClientSecret)
	}
	if len(id.SSOEmailDomains) != 2 || id.SSOEmailDomains[0] != "example.com" {
		t.Fatalf("domains = %v", id.SSOEmailDomains)
	}
	if len(id.Mappings) != 1 || id.Mappings[0].Group != "eng" || id.Mappings[0].Role != "Builder" {
		t.Fatalf("mappings = %+v", id.Mappings)
	}
	if !id.MappingsSet {
		t.Fatal("mappings present but MappingsSet is false")
	}
	// A list is accepted too, and an absent key stays nil so apply keeps it.
	list, err := Parse([]byte("identity:\n  sso_email_domains: [a.test, b.test]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Identity.SSOEmailDomains) != 2 {
		t.Fatalf("list domains = %v", list.Identity.SSOEmailDomains)
	}
	absent, err := Parse([]byte("identity:\n  mappings: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if absent.Identity.SSOEmailDomains != nil {
		t.Fatalf("absent domains = %v", absent.Identity.SSOEmailDomains)
	}
	if !absent.Identity.MappingsSet || len(absent.Identity.Mappings) != 0 {
		t.Fatalf("empty mappings must be present and empty: %+v", absent.Identity)
	}
	noRules, err := Parse([]byte("identity:\n  oidc:\n    client_id: x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if noRules.Identity.MappingsSet {
		t.Fatal("absent mappings must not be treated as an empty list")
	}
}

func TestParseIdentityRejectsUnsafeValues(t *testing.T) {
	cases := map[string]string{
		"workspace document": `
workspace: main
identity:
  oidc:
    issuer: https://idp.example.com
`,
		"plaintext secret": `
identity:
  oidc:
    client_secret:
      value: hunter2
`,
		"secret without env": `
identity:
  oidc:
    client_secret: {}
`,
		"bad env name": `
identity:
  oidc:
    client_secret:
      from_env: lower-case
`,
		"http issuer": `
identity:
  oidc:
    issuer: http://idp.example.com
    enabled: true
`,
		"bad domain": `
identity:
  sso_email_domains: [not-a-domain]
`,
		"duplicate rule": `
identity:
  mappings:
    - {group: eng, workspace: main, role: Builder}
    - {group: ENG, workspace: MAIN, role: builder}
`,
	}
	for name, yaml := range cases {
		if _, err := Parse([]byte(yaml)); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}
