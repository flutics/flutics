package manifest

import (
	"strings"
	"testing"
)

const agentManifest = `
manifest: 1
name: Deals
slug: deals
toolchain: "2026.10"
agent: read
tables:
  deals:
    columns:
      name: { type: text }
      stage: { type: enum, values: [open, won] }
    rls: { select: "true" }
queries:
  - id: open_deals
    description: Open deals
    sql: "select id from deals order by id"
    args:
      stage: { type: enum, ref: deals.stage, optional: true, description: Only this stage }
actions:
  - id: close_deal
    description: Close a deal
    kind: merge_data
    table: deals
    agent: { enabled: true, confirm: true }
    args:
      id: { description: Deal id }
      stage: { optional: true }
`

func TestParseAgentFlags(t *testing.T) {
	m, err := Parse([]byte(agentManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.AgentMode() != AgentRead {
		t.Fatalf("mode = %q", m.AgentMode())
	}
	if q := m.Query("open_deals"); q == nil || !m.QueryExposed(q) {
		t.Fatal("query not exposed under read")
	}
	a := m.Action("close_deal")
	if a == nil || !m.ActionExposed(a) || !a.AgentConfirm {
		t.Fatalf("action = %+v", a)
	}
	if got := a.Args[0].Description; got != "Deal id" {
		t.Fatalf("arg description = %q", got)
	}
	if got := m.Query("open_deals").Args[0].Description; got != "Only this stage" {
		t.Fatalf("query arg description = %q", got)
	}
	vr := Validate(m)
	if !vr.OK() {
		t.Fatalf("errors: %v", vr.Errors)
	}
}

func TestAgentNoneHidesEverything(t *testing.T) {
	src := strings.Replace(agentManifest, "agent: read", "agent: none", 1)
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range m.Queries {
		if m.QueryExposed(q) {
			t.Fatalf("query %s exposed under none", q.ID)
		}
	}
	for _, a := range m.Actions {
		if m.ActionExposed(a) {
			t.Fatalf("action %s exposed under none", a.ID)
		}
	}
}

func TestAgentWarnings(t *testing.T) {
	src := `
manifest: 1
name: Notes
slug: notes
toolchain: "2026.10"
tables:
  notes:
    columns:
      body: { type: text }
    rls: { select: "true" }
queries:
  - id: all_notes
    sql: "select id from notes"
actions:
  - id: add_note
    kind: insert_data
    table: notes
    agent: true
    args:
      body: {}
`
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	vr := Validate(m)
	if !vr.OK() {
		t.Fatalf("errors: %v", vr.Errors)
	}
	var missingDesc, noOrder bool
	for _, w := range vr.Warnings {
		if w.Path == "queries.all_notes.description" {
			missingDesc = true
		}
		if w.Path == "queries.all_notes.sql" && strings.Contains(w.Message, "order by") {
			noOrder = true
		}
	}
	if !missingDesc || !noOrder {
		t.Fatalf("warnings: %+v", vr.Warnings)
	}
}

func TestSanitizeDescription(t *testing.T) {
	got := SanitizeDescription("<b>Hello</b>  `world`\n\tagain", 20)
	if got != "Hello world again" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("x", 30)
	if got := SanitizeDescription(long, 10); got != strings.Repeat("x", 10) {
		t.Fatalf("truncate: %q", got)
	}
}

func TestAgentToolName(t *testing.T) {
	if got := AgentToolName("sales-crm", "my_open_deals"); got != "sales-crm__my_open_deals" {
		t.Fatalf("got %q", got)
	}
	long := AgentToolName("sales-crm", strings.Repeat("a", 80))
	if len(long) != 64 || !strings.Contains(long, "_") {
		t.Fatalf("got %q (%d)", long, len(long))
	}
}
