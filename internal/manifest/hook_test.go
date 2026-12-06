package manifest

import (
	"strings"
	"testing"
)

const hookBase = `
manifest: 1
name: Hook
slug: hook-app
secrets:
  - name: intake_secret
tables:
  t:
    columns:
      a: { type: text }
exports:
  - name: ingest
    kind: action
    visibility: workspace
actions:
`

func hookErrs(t *testing.T, actions string) string {
	t.Helper()
	m, err := Parse([]byte(hookBase + actions))
	if err != nil {
		return "parse: " + err.Error()
	}
	return Validate(m).Error()
}

func TestHookActionValidation(t *testing.T) {
	ok := `
  - id: ingest
    kind: insert_data
    table: t
    args: { a: { type: text } }
    hook: { secret: intake_secret }
`
	for name, c := range map[string]struct{ actions, want string }{
		"undeclared secret": {strings.Replace(ok, "intake_secret", "nope", 1), "hook.secret"},
		"anonymous":         {ok + "    allow_anonymous: true\n", "allow_anonymous"},
		"unknown key":       {strings.Replace(ok, "{ secret: intake_secret }", "{ secret: intake_secret, x: 1 }", 1), "unknown key"},
		"webhook kind":      {"  - id: ingest\n    kind: call_webhook\n    request: { url: 'https://e.test' }\n    hook: { secret: intake_secret }\n", "cannot be hooks"},
		"optional sync":     {"  - id: ingest\n    kind: call_webhook\n    request: { url: 'https://e.test', optional: true }\n", "only after_commit"},
	} {
		if got := hookErrs(t, c.actions); !strings.Contains(got, c.want) {
			t.Errorf("%s: want error containing %q, got %q", name, c.want, got)
		}
	}
	if got := hookErrs(t, ok); !strings.Contains(got, "cannot be exported") {
		t.Errorf("exported hook action must be refused, got %q", got)
	}
	noExport := strings.Replace(hookBase, "exports:\n  - name: ingest\n    kind: action\n    visibility: workspace\n", "", 1)
	m, err := Parse([]byte(noExport + ok))
	if err != nil {
		t.Fatal(err)
	}
	if r := Validate(m); !r.OK() {
		t.Fatalf("valid hook action rejected: %s", r.Error())
	}
	if h := m.Action("ingest").Hook; h == nil || h.Secret != "intake_secret" {
		t.Fatalf("hook not parsed: %+v", h)
	}
}
