package server

import (
	"strings"
	"testing"
)

func TestMCPToolBudgetPerToken(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	e.svc.Cfg.DisableRateLimit = false
	e.svc.Limiter.Disabled = false

	admin := e.login("admin")
	settings := "/api/v1/workspaces/ws-a/agent/settings"
	if st := admin.do("PUT", settings, map[string]any{"enabled": true, "writes": true, "budget_per_hour": 2}, nil); st != 200 {
		t.Fatalf("agent settings: %d", st)
	}
	var tokA, tokB struct {
		Token string
	}
	if st := admin.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp-a", "workspace": "ws-a", "scopes": []string{"*"}}, &tokA); st != 201 {
		t.Fatalf("token a: %d", st)
	}
	if st := admin.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp-b", "workspace": "ws-a", "scopes": []string{"*"}}, &tokB); st != 201 {
		t.Fatalf("token b: %d", st)
	}
	for i := 0; i < 2; i++ {
		if _, isErr := mcpCallTool(t, e, tokA.Token, "list_workspaces", nil); isErr {
			t.Fatalf("call %d: budget should not be exhausted yet", i+1)
		}
	}
	if _, isErr := mcpCallTool(t, e, tokA.Token, "list_workspaces", nil); !isErr {
		t.Fatal("token A should be over hourly budget")
	}
	if _, isErr := mcpCallTool(t, e, tokB.Token, "list_workspaces", nil); isErr {
		t.Fatal("token B should not share token A's budget")
	}
}

func TestMCPToolBudgetNotDoubleChargedOnAgentCall(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	e.svc.Cfg.DisableRateLimit = false
	e.svc.Limiter.Disabled = false

	admin := e.login("admin")
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/agent/settings", map[string]any{"enabled": true, "writes": true, "budget_per_hour": 1}, nil); st != 200 {
		t.Fatalf("agent settings: %d", st)
	}
	var tok struct {
		Token string
	}
	if st := admin.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp-one", "workspace": "ws-a", "scopes": []string{"*"}}, &tok); st != 201 {
		t.Fatalf("token: %d", st)
	}
	args := map[string]any{"workspace": "ws-a", "app": "tasks", "id": "list_tasks"}
	if _, isErr := mcpCallTool(t, e, tok.Token, "run_query", args); isErr {
		t.Fatalf("first run_query: isErr")
	}
	if out, isErr := mcpCallTool(t, e, tok.Token, "run_query", args); !isErr || !strings.Contains(out, "budget") {
		t.Fatalf("second run_query should hit budget once, not twice: isErr=%v out=%q", isErr, out)
	}
}
