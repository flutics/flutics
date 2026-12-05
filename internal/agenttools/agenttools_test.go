package agenttools

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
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
	return appFromYAML(t, fixtureYAML)
}

// appFromYAML parses and validates a manifest for a tool-registry fixture.
func appFromYAML(t *testing.T, src string) App {
	t.Helper()
	m, err := manifest.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	vr := manifest.Validate(m)
	if !vr.OK() {
		t.Fatalf("fixture invalid: %v", vr.Errors)
	}
	return App{Slug: m.Slug, Name: m.Name, Description: m.Description, Owner: "Robin", Manifest: m}
}

const billingYAML = `
manifest: 1
name: Billing
slug: billing
description: Charges and invoices.
toolchain: "2026.10"
agent: all
tables:
  charges:
    columns: { label: { type: text, required: true } }
    rls: { select: "true", insert: "true" }
actions:
  - id: charge
    description: Charge a customer
    kind: insert_data
    table: charges
    agent: { enabled: true, confirm: true }
    args: { label: { description: Charge label } }
exports:
  - name: charge
    kind: action
    visibility: protected
    share_with: [app:crm]
`

const crmImporterYAML = `
manifest: 1
name: CRM
slug: crm
description: Deals and charges.
toolchain: "2026.10"
agent: all
imports: [billing.charge]
tables:
  deals:
    columns: { title: { type: text, required: true } }
    rls: { select: "true" }
queries:
  - id: deals
    description: Deals
    sql: "select id, title from deals order by title"
`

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

func TestImportedActionsUseRegistryPolicy(t *testing.T) {
	apps := func() []App { return []App{appFromYAML(t, crmImporterYAML), appFromYAML(t, billingYAML)} }
	tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: apps()})
	imported := Find(tools, "crm", Action, "billing.charge")
	if imported == nil {
		t.Fatalf("imported action missing: %v", names(tools))
	}
	if imported.Name != "crm__billing__charge" || imported.ID != "billing.charge" || imported.App != "crm" {
		t.Fatalf("imported tool: %+v", imported)
	}
	if !imported.Confirm || imported.ActionKind != "insert_data" {
		t.Fatalf("imported confirmation/kind: %+v", imported)
	}
	if imported.InputSchema.Properties["label"].Description != "Charge label" {
		t.Fatalf("imported args: %+v", imported.InputSchema.Properties)
	}
	if !strings.Contains(imported.Description, "imported from Billing") {
		t.Fatalf("imported description: %q", imported.Description)
	}

	// The importing app still has to opt into actions (agent: all).
	crm := appFromYAML(t, crmImporterYAML)
	crm.Manifest.Agent = manifest.AgentRead
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{crm, appFromYAML(t, billingYAML)}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed under agent: read")
	}
	crm.Manifest.Agent = ""
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{crm, appFromYAML(t, billingYAML)}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with importer unset")
	}
	unset := appFromYAML(t, billingYAML)
	unset.Manifest.Agent = ""
	unset.Manifest.Action("charge").Agent = nil
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{appFromYAML(t, crmImporterYAML), unset}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with exporter unset")
	}
	crm.Manifest.Agent = manifest.AgentNone
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{crm, appFromYAML(t, billingYAML)}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatalf("agent: none importer exposed imports: %v", names(got))
	}

	// The exporter's manifest policy applies too: agent: none hides it, and a
	// per-action agent: false is not overridden by the import.
	billing := appFromYAML(t, billingYAML)
	billing.Manifest.Agent = manifest.AgentNone
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{appFromYAML(t, crmImporterYAML), billing}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with exporter agent: none")
	}
	billing = appFromYAML(t, billingYAML)
	off := false
	billing.Manifest.Action("charge").Agent = &off
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{appFromYAML(t, crmImporterYAML), billing}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with exporter agent: false")
	}

	// Workspace app switches apply to both apps.
	settings := DefaultSettings()
	settings.Apps = map[string]bool{"crm": false}
	if got := Build(BuildInput{Perms: member(), Settings: settings, Apps: apps()}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with importer switched off")
	}
	settings.Apps = map[string]bool{"billing": false}
	if got := Build(BuildInput{Perms: member(), Settings: settings, Apps: apps()}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed with exporter switched off")
	}

	// App-restricted tokens must allow both the importing and exporting app.
	other := Build(BuildInput{Perms: member(), Scopes: []string{"agent:read", "agent:write", "agent:app:other"}, Settings: DefaultSettings(), Apps: apps()})
	if Find(other, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed to agent:app:other")
	}
	importerOnly := Build(BuildInput{Perms: member(), Scopes: []string{"agent:read", "agent:write", "agent:app:crm"}, Settings: DefaultSettings(), Apps: apps()})
	if Find(importerOnly, "crm", Action, "billing.charge") != nil {
		t.Fatal("imported action exposed without the exporter app scope")
	}
	both := Build(BuildInput{Perms: member(), Scopes: []string{"agent:read", "agent:write", "agent:app:crm", "agent:app:billing"}, Settings: DefaultSettings(), Apps: apps()})
	if Find(both, "crm", Action, "billing.charge") == nil {
		t.Fatalf("imported action hidden with both app scopes: %v", names(both))
	}

	// Group requirements on the exporter's action apply.
	billing = appFromYAML(t, billingYAML)
	billing.Manifest.Action("charge").Require = "finance"
	if got := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{appFromYAML(t, crmImporterYAML), billing}}); Find(got, "crm", Action, "billing.charge") != nil {
		t.Fatal("group-gated imported action exposed without the group")
	}
	if got := Build(BuildInput{Perms: member(), Groups: []string{"Finance"}, Settings: DefaultSettings(), Apps: []App{appFromYAML(t, crmImporterYAML), billing}}); Find(got, "crm", Action, "billing.charge") == nil {
		t.Fatal("group-gated imported action hidden with the group")
	}

	// Confirm destructive actions covers imported actions too.
	billing = appFromYAML(t, billingYAML)
	billing.Manifest.Action("charge").AgentConfirm = false
	billing.Manifest.Action("charge").Kind = "delete_data"
	billing.Manifest.Action("charge").Table = "charges"
	guarded := DefaultSettings()
	guarded.ConfirmDestructive = true
	got := Build(BuildInput{Perms: member(), Settings: guarded, Apps: []App{appFromYAML(t, crmImporterYAML), billing}})
	if a := Find(got, "crm", Action, "billing.charge"); a == nil || !a.Confirm {
		t.Fatalf("destructive imported action not confirmed: %+v", a)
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

const deskYAML = `
manifest: 1
name: Desk
slug: desk
toolchain: "2026.10"
tables:
  notes:
    columns:
      title: { type: text, required: true }
      kind: { type: enum, values: [memo, task] }
    rls: { select: "true", insert: "true", update: "true" }
actions:
  - id: edit_note
    kind: merge_data
    table: notes
    args: { id: {}, title: {}, kind: { optional: true, default: memo } }
`

func TestAgentDefaultIsReadOnly(t *testing.T) {
	const src = deskYAML + `  - id: add_note
    kind: insert_data
    table: notes
    args: { title: {} }
  - id: drop_note
    kind: delete_data
    table: notes
    args: { id: {} }
  - id: ping
    kind: call_webhook
    request: { url: "https://example.com" }
  - id: add_pair
    kind: transaction
    args: { title: { type: text } }
    mutations:
      - { kind: insert, table: notes, args: { title: ":title" } }
queries:
  - id: notes
    sql: "select id from notes order by id"
`
	ids := []string{"edit_note", "add_note", "drop_note", "ping", "add_pair"}
	app := appFromYAML(t, src)
	build := func() []*Tool {
		return Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}})
	}
	if got := build(); len(got) != 1 || got[0].Kind != Query {
		t.Fatalf("no agent setting must expose queries only: %v", names(got))
	}

	// Per-action allow exposes that action only.
	on := true
	for _, a := range app.Manifest.Actions {
		if a.ID == "drop_note" {
			a.Agent = &on
		}
	}
	if got := build(); len(got) != 2 || Find(got, "desk", Action, "drop_note") == nil {
		t.Fatalf("agent: true on one action: %v", names(got))
	}

	app = appFromYAML(t, "agent: all\n"+strings.TrimPrefix(src, "\n"))
	got := build()
	for _, id := range ids {
		if Find(got, "desk", Action, id) == nil {
			t.Fatalf("agent: all hid %s: %v", id, names(got))
		}
	}
	tool := Find(got, "desk", Action, "edit_note")
	if r := tool.InputSchema.Required; len(r) != 1 || r[0] != "id" {
		t.Fatalf("merge_data requires only its key: %v", r)
	}
	kind := tool.InputSchema.Properties["kind"]
	if len(kind.Enum) != 3 || kind.Enum[2] != nil {
		t.Fatalf("optional enum must accept null: %v", kind.Enum)
	}
	if kind.Default != nil {
		t.Fatalf("a merge_data default would overwrite an omitted column: %s", kind.Default)
	}
}

func TestToolNamesNeverCollide(t *testing.T) {
	app := appFromYAML(t, "agent: all"+deskYAML+`  - id: notes
    kind: insert_data
    table: notes
    args: { title: {} }
  - id: notes_action
    kind: insert_data
    table: notes
    args: { title: {} }
queries:
  - id: notes
    sql: "select id from notes order by id"
`)
	check := func() {
		t.Helper()
		tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{app}})
		seen := map[string]bool{}
		for _, tool := range tools {
			if seen[tool.Name] {
				t.Fatalf("duplicate tool name: %v", names(tools))
			}
			seen[tool.Name] = true
		}
		for id, want := range map[string]string{"notes": "desk__notes_action_action", "notes_action": "desk__notes_action"} {
			if a := Find(tools, "desk", Action, id); a == nil || a.Name != want {
				t.Fatalf("action %s: want name %s, got %v", id, want, names(tools))
			}
		}
	}
	check()
	// Hiding the query must not hand its tool name to the write.
	off := false
	app.Manifest.Queries[0].Agent = &off
	check()
}

func TestImportedActionNameYieldsToLocalIDs(t *testing.T) {
	crm := appFromYAML(t, crmImporterYAML+`actions:
  - id: billing__charge
    kind: insert_data
    table: deals
    args: { title: {} }
`)
	tools := Build(BuildInput{Perms: member(), Settings: DefaultSettings(), Apps: []App{crm, appFromYAML(t, billingYAML)}})
	local, imported := Find(tools, "crm", Action, "billing__charge"), Find(tools, "crm", Action, "billing.charge")
	if local == nil || imported == nil || local.Name != "crm__billing__charge" || imported.Name != "crm__billing__charge_action" {
		t.Fatalf("tools = %v", names(tools))
	}
}
