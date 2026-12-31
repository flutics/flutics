package server

import (
	"strings"
	"testing"
)

const queryGateYAML = `
manifest: 1
name: Gate
slug: query-gate
agent: all
toolchain: "2026.10"
tables:
  items:
    columns:
      label: { type: text }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: members_only
    require: sales-ops
    sql: "select label from items"
actions:
  - id: add
    kind: insert_data
    table: items
    args:
      label: {}
`

func TestQueryRequireHTTPAndMCP(t *testing.T) {
	e := setup(t)
	e.svc.Cfg.MCPEnabled = true
	g, err := e.svc.CreateGroup(ctx, e.wsA.ID, "Sales Ops", "", "local", nil)
	must(t, err)
	must(t, e.svc.SetGroupMembers(ctx, e.wsA.ID, g.ID, []string{e.users["member"].ID}))
	publishAgentYAML(t, e, queryGateYAML)

	path := scopedAppAPI("ws-a", "query-gate", "/queries/members_only")
	viewer := e.login("viewer")
	if st := viewer.do("POST", path, map[string]any{}, nil); st != 403 {
		t.Fatalf("viewer without sales-ops: %d", st)
	}
	member := e.login("member")
	if st := member.do("POST", path, map[string]any{}, nil); st != 200 {
		t.Fatalf("member in sales-ops: %d", st)
	}

	admin := e.login("admin")
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/agent/settings", map[string]any{"enabled": true, "writes": true}, nil); st != 200 {
		t.Fatalf("agent settings: %d", st)
	}
	var vtok, mtok struct{ Token string }
	if st := viewer.do("POST", "/api/v1/me/tokens", map[string]any{"name": "v", "workspace": "ws-a", "scopes": []string{"*"}}, &vtok); st != 201 {
		t.Fatalf("viewer token: %d", st)
	}
	if st := member.do("POST", "/api/v1/me/tokens", map[string]any{"name": "m", "workspace": "ws-a", "scopes": []string{"*"}}, &mtok); st != 201 {
		t.Fatalf("member token: %d", st)
	}
	if _, isErr := mcpCallTool(t, e, vtok.Token, "run_query", map[string]any{"app": "query-gate", "id": "members_only"}); !isErr {
		t.Fatal("viewer MCP run_query should be refused")
	}
	out, isErr := mcpCallTool(t, e, mtok.Token, "run_query", map[string]any{"app": "query-gate", "id": "members_only"})
	if isErr {
		t.Fatalf("member MCP: %s", out)
	}
	if strings.Contains(out, "missing required group") {
		t.Fatalf("unexpected: %s", out)
	}
}
