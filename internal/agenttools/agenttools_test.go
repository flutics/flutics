package agenttools

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/rbac"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtureYAML = `
manifest: 1
name: Sales CRM
slug: sales-crm
description: Deals and the people working them.
toolchain: "2026.10"
agent: read
tables:
  deals:
    columns:
      name: { type: text, required: true }
      stage: { type: enum, values: [open, won, lost] }
      amount: { type: "numeric(12,2)" }
    rls: { select: "true", insert: "true", update: "true", delete: "true" }
queries:
  - id: my_open_deals
    description: Deals I own that are still open
    sql: "select id, name, amount from deals where stage = 'open' order by name"
    args:
      limit: { type: int, optional: true, description: "Maximum rows to return" }
    rate_limit: 120/min
actions:
  - id: update_deal
    description: Change stage or amount of a deal
    kind: merge_data
    table: deals
    agent: true
    args:
      id: { description: Deal id from my_open_deals }
      stage: { optional: true, description: New stage }
      amount: { optional: true }
    rate_limit: 60/min
  - id: delete_deal
    kind: delete_data
    table: deals
    agent: false
    args:
      id: {}
    rate_limit: 60/min
`

func fixture(t *testing.T) App {
	t.Helper()
	m, err := manifest.Parse([]byte(fixtureYAML))
	if err != nil {
		t.Fatal(err)
	}
	vr := manifest.Validate(m)
	if !vr.OK() {
		t.Fatalf("fixture invalid: %v", vr.Errors)
	}
	return App{Slug: m.Slug, Name: m.Name, Description: m.Description, Owner: "Robin", Manifest: m}
}

func member() rbac.Set {
	return rbac.Set{rbac.AppsRead: true, rbac.AppsExecute: true, rbac.WorkspacesRead: true}
}

func viewer() rbac.Set {
	return rbac.Set{rbac.AppsRead: true, rbac.WorkspacesRead: true}
}

func TestMemberGetsQueriesAndOptedInActions(t *testing.T) {
	tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{fixture(t)}})
	if len(tools) != 2 {
		t.Fatalf("tools = %v", names(tools))
	}
	q := Find(tools, "sales-crm", Query, "my_open_deals")
	if q == nil || !q.Annotations.ReadOnlyHint || q.Annotations.DestructiveHint != nil {
		t.Fatalf("query tool: %+v", q)
	}
	a := Find(tools, "sales-crm", Action, "update_deal")
	if a == nil {
		t.Fatal("update_deal not exposed")
	}
	if a.Annotations.ReadOnlyHint || a.Annotations.DestructiveHint == nil || !*a.Annotations.DestructiveHint {
		t.Fatalf("merge annotations: %+v", a.Annotations)
	}
	if Find(tools, "sales-crm", Action, "delete_deal") != nil {
		t.Fatal("agent: false action exposed")
	}
	if a.InputSchema.Properties["id"].Description == "" || a.InputSchema.Properties["stage"].Description != "New stage" {
		t.Fatalf("arg descriptions missing: %+v", a.InputSchema.Properties)
	}
	if q.InputSchema.Properties["limit"].Description != "Maximum rows to return" {
		t.Fatalf("query arg description missing: %+v", q.InputSchema.Properties["limit"])
	}
}

func TestViewerGetsQueriesOnly(t *testing.T) {
	tools := Build(BuildInput{Perms: viewer(), Settings: DefaultSettings(), Apps: []App{fixture(t)}})
	if len(tools) != 1 || tools[0].Kind != Query {
		t.Fatalf("viewer tools = %v", names(tools))
	}
}

func TestAgentFlagsAndSettings(t *testing.T) {
	app := fixture(t)
	app.Manifest.Agent = manifest.AgentNone
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}}); len(got) != 0 {
		t.Fatalf("agent none: %v", names(got))
	}
	app.Manifest.Agent = manifest.AgentAll
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}}); Find(got, "sales-crm", Action, "delete_deal") != nil {
		t.Fatal("agent: false still exposed under all")
	}
	off := DefaultSettings()
	off.Enabled = false
	if got := Build(BuildInput{Perms: member(), Settings: off, Apps: []App{app}}); len(got) != 0 {
		t.Fatalf("workspace disabled: %v", names(got))
	}
	noWrites := DefaultSettings()
	noWrites.Writes = false
	if got := Build(BuildInput{Perms: member(), Settings: noWrites, Apps: []App{app}}); len(got) != 1 {
		t.Fatalf("writes disabled: %v", names(got))
	}
	perApp := DefaultSettings()
	perApp.Apps = map[string]bool{"sales-crm": false}
	if got := Build(BuildInput{Perms: member(), Settings: perApp, Apps: []App{app}}); len(got) != 0 {
		t.Fatalf("per-app off: %v", names(got))
	}
}

func TestTokenScopes(t *testing.T) {
	app := fixture(t)
	if got := Build(BuildInput{Perms: member(), Scopes: []string{"agent:read"}, Settings: DefaultSettings(), Apps: []App{app}}); len(got) != 1 {
		t.Fatalf("agent:read: %v", names(got))
	}
	if got := Build(BuildInput{Perms: member(), Scopes: []string{"agent:app:other"}, Settings: DefaultSettings(), Apps: []App{app}}); len(got) != 0 {
		t.Fatalf("agent:app:other: %v", names(got))
	}
	if got := Build(BuildInput{Perms: member(), Scopes: []string{"agent:read", "agent:app:sales-crm"}, Settings: DefaultSettings(), Apps: []App{app}}); len(got) != 1 {
		t.Fatalf("agent:app:sales-crm: %v", names(got))
	}
}

func TestGroupRequirement(t *testing.T) {
	app := fixture(t)
	app.Manifest.Queries[0].Require = "finance"
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}}); Find(got, "sales-crm", Query, "my_open_deals") != nil {
		t.Fatal("group-gated query exposed without the group")
	}
	if got := Build(BuildInput{Perms: member(), Groups: []string{"Finance"}, Settings: DefaultSettings(), Apps: []App{app}}); Find(got, "sales-crm", Query, "my_open_deals") == nil {
		t.Fatal("group-gated query hidden with the group")
	}
}

func TestLongName(t *testing.T) {
	app := fixture(t)
	q := &manifest.Query{ID: "a_very_long_query_identifier_that_goes_past_the_client_limit", SQL: "select id from deals order by id", Description: "x"}
	app.Manifest.Queries = []*manifest.Query{q}
	if vr := manifest.Validate(app.Manifest); !vr.OK() {
		t.Fatalf("manifest invalid: %v", vr.Errors)
	}
	tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}})
	long := Find(tools, "sales-crm", Query, q.ID)
	if long == nil {
		t.Fatalf("tools = %v", names(tools))
	}
	if len(long.Name) > 64 || long.FullName == long.Name {
		t.Fatalf("name %q full %q", long.Name, long.FullName)
	}
}

func TestSchemaGolden(t *testing.T) {
	app := fixture(t)
	tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}})
	b, err := json.MarshalIndent(tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "sales_crm_tools.json")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run go test -run TestSchemaGolden -update): %v", err)
	}
	if string(want) != string(append(b, '\n')) {
		t.Fatalf("tool schema changed; review and run with -update:\n%s", b)
	}
}

func names(tools []*Tool) []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.Name
	}
	return out
}
