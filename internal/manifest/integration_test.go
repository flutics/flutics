package manifest

import (
	"strings"
	"testing"
)

const integrationBase = `
manifest: 1
name: Meta app
slug: meta-app
toolchain: "2026.10"
secrets:
  - name: meta_hook
tables:
  events:
    columns:
      title: { type: text }
`

const integrationHook = `
actions:
  - id: meta_event
    kind: insert_data
    table: events
    hook: { secret: meta_hook }
    args:
      title: {}
integrations:
  - provider: meta
    action: meta_event
`

func TestIntegrationDeclaration(t *testing.T) {
	m := mustParse(t, integrationBase+integrationHook)
	if r := Validate(m); !r.OK() {
		t.Fatalf("valid integration rejected: %s", r.Error())
	}
	if in := m.Integration("meta"); in == nil || in.Action != "meta_event" {
		t.Fatalf("integration: %+v", in)
	}
}

func TestIntegrationValidation(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown provider": {
			strings.Replace(integrationHook, "provider: meta", "provider: github", 1), "must be meta"},
		"missing action": {
			strings.Replace(integrationHook, "action: meta_event", "action: nope", 1), `action "nope" is not declared`},
		"not a hook": {`
actions:
  - id: meta_event
    kind: insert_data
    table: events
    args:
      title: {}
integrations:
  - provider: meta
    action: meta_event
`, "must be a hook action"},
	} {
		t.Run(name, func(t *testing.T) {
			m := mustParse(t, integrationBase+tc.yaml)
			r := Validate(m)
			if r.OK() || !strings.Contains(r.Error(), tc.want) {
				t.Fatalf("got %v, want %q", r, tc.want)
			}
		})
	}
}

func TestIntegrationSendPermission(t *testing.T) {
	m := mustParse(t, integrationBase+integrationHook+"permissions: [integrations:send]\n")
	if r := Validate(m); !r.OK() {
		t.Fatalf("permission rejected: %s", r.Error())
	}
	if !m.HasPermission("integrations:send") {
		t.Fatal("permission not recorded")
	}
	bad := mustParse(t, integrationBase+integrationHook+"permissions: [send]\n")
	if r := Validate(bad); r.OK() {
		t.Fatal("unknown permission accepted")
	}
}

func TestIntegrationUnknownKey(t *testing.T) {
	yaml := integrationBase + strings.Replace(integrationHook, "    action: meta_event", "    action: meta_event\n    extra: 1", 1)
	if _, err := Parse([]byte(yaml)); err == nil {
		t.Fatal("unknown integration key accepted")
	}
}
