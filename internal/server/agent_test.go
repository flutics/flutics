package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

const agentAppYAML = `
manifest: 1
name: Tasks
slug: tasks
description: Team tasks.
toolchain: "2026.10"
agent: read
tables:
  tasks:
    columns:
      title: { type: text, required: true }
      done: { type: boolean, default: false }
    rls: { select: "true", insert: "true", update: "true", delete: "true" }
queries:
  - id: list_tasks
    description: All tasks
    sql: "select id, title, done from tasks order by title"
  - id: hidden_tasks
    description: Never exposed
    agent: false
    sql: "select id from tasks order by id"
actions:
  - id: add_task
    description: Add a task
    kind: insert_data
    table: tasks
    agent: true
    args:
      title: { description: Task title }
  - id: update_task
    description: Change a task
    kind: merge_data
    table: tasks
    agent: true
    args:
      id: { description: Task id }
      title: { optional: true, description: New title }
  - id: delete_task
    kind: delete_data
    table: tasks
    agent: false
    args:
      id: {}
`

func publishAgentApp(t *testing.T, e *env) {
	t.Helper()
	perms, err := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	must(t, err)
	_, err = e.svc.Publish(ctx, core.PublishInput{
		WorkspaceID: e.wsA.ID, ManifestYAML: []byte(agentAppYAML), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test",
	})
	must(t, err)
}

func toolNames(t *testing.T, c *client) map[string]bool {
	t.Helper()
	var out struct {
		Tools []struct {
			Name string `json:"name"`
			App  string `json:"app"`
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"tools"`
	}
	if st := c.do("GET", "/api/v1/workspaces/ws-a/agent/tools", nil, &out); st != 200 {
		t.Fatalf("tools: %d", st)
	}
	names := map[string]bool{}
	for _, tool := range out.Tools {
		names[tool.Name] = true
	}
	return names
}

func TestAgentToolListsByRole(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	member := toolNames(t, e.login("member"))
	if !member["tasks__list_tasks"] || !member["tasks__add_task"] || !member["tasks__update_task"] {
		t.Fatalf("member tools: %v", member)
	}
	if member["tasks__delete_task"] || member["tasks__hidden_tasks"] {
		t.Fatalf("member saw opted-out tools: %v", member)
	}
	viewer := toolNames(t, e.login("viewer"))
	for name := range viewer {
		if strings.HasPrefix(name, "tasks__") && name != "tasks__list_tasks" {
			t.Fatalf("viewer saw a write tool: %v", viewer)
		}
	}
	if !viewer["tasks__list_tasks"] {
		t.Fatalf("viewer tools: %v", viewer)
	}
}

func TestAgentCallEnforcesExposureAndWrites(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	member := e.login("member")
	base := "/api/v1/workspaces/ws-a/agent/call"
	var out map[string]any
	if st := member.do("POST", base, map[string]any{"app": "tasks", "kind": "query", "id": "list_tasks"}, &out); st != 200 {
		t.Fatalf("query: %d %v", st, out)
	}
	if st := member.do("POST", base, map[string]any{"app": "tasks", "kind": "action", "id": "add_task", "args": map[string]any{"title": "one"}}, &out); st != 200 {
		t.Fatalf("action: %d %v", st, out)
	}
	if out["rows_affected"].(float64) != 1 {
		t.Fatalf("action result: %v", out)
	}
	viewer := e.login("viewer")
	if st := viewer.do("POST", base, map[string]any{"app": "tasks", "kind": "action", "id": "add_task", "args": map[string]any{"title": "x"}}, nil); st != 404 {
		t.Fatalf("viewer action: %d", st)
	}
	if st := member.do("POST", base, map[string]any{"app": "tasks", "kind": "query", "id": "hidden_tasks"}, nil); st != 404 {
		t.Fatalf("opted-out query: %d", st)
	}
}

func TestAgentAdminSwitches(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	admin, member := e.login("admin"), e.login("member")
	base := "/api/v1/workspaces/ws-a/agent"
	if st := admin.do("PUT", base+"/settings", map[string]any{"enabled": true, "writes": false, "budget_per_hour": 600}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	tools := toolNames(t, member)
	if tools["tasks__add_task"] {
		t.Fatalf("writes off: %v", tools)
	}
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "action", "id": "add_task", "args": map[string]any{"title": "x"}}, nil); st != 404 {
		t.Fatalf("write with writes off: %d", st)
	}
	if st := admin.do("PUT", base+"/settings", map[string]any{"enabled": false, "writes": true}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	for name := range toolNames(t, member) {
		if strings.HasPrefix(name, "tasks__") {
			t.Fatalf("agents off still lists %s", name)
		}
	}
	// Per-app switch hides one app but not the rest.
	if st := admin.do("PUT", base+"/settings", map[string]any{"enabled": true, "writes": true, "apps": map[string]bool{"tasks": false}}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	for name := range toolNames(t, member) {
		if strings.HasPrefix(name, "tasks__") {
			t.Fatalf("per-app off still lists %s", name)
		}
	}
}

func TestAgentConfirmationAndPaging(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	e.svc.Cfg.AgentPageRows = 2
	admin, member := e.login("admin"), e.login("member")
	base := "/api/v1/workspaces/ws-a/agent"
	if st := admin.do("PUT", base+"/settings", map[string]any{"enabled": true, "writes": true, "confirm_destructive": true}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	var out map[string]any
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "action", "id": "update_task", "args": map[string]any{"id": "00000000-0000-0000-0000-000000000000"}}, &out); st != 409 {
		t.Fatalf("confirmation: %d %v", st, out)
	}
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "action", "id": "update_task", "confirmed": true, "args": map[string]any{"id": "00000000-0000-0000-0000-000000000000"}}, nil); st == 409 {
		t.Fatal("confirmed action still asked for confirmation")
	}
	for i := 0; i < 5; i++ {
		if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "action", "id": "add_task", "args": map[string]any{"title": fmt.Sprintf("t%d", i)}}, nil); st != 200 {
			t.Fatalf("seed %d: %d", i, st)
		}
	}
	out = nil
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "query", "id": "list_tasks"}, &out); st != 200 {
		t.Fatalf("page 1: %d", st)
	}
	if out["row_count"].(float64) != 2 || out["next_cursor"] == nil {
		t.Fatalf("page 1: %v", out)
	}
	cursor := out["next_cursor"].(string)
	var page2 map[string]any
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "query", "id": "list_tasks", "cursor": cursor}, &page2); st != 200 {
		t.Fatalf("page 2: %d", st)
	}
	if page2["row_count"].(float64) != 2 {
		t.Fatalf("page 2: %v", page2)
	}
	if st := member.do("POST", base+"/call", map[string]any{"app": "tasks", "kind": "query", "id": "hidden_tasks", "cursor": cursor}, nil); st != 404 {
		t.Fatalf("cursor on another query: %d", st)
	}
}

func TestAgentTokenScopesAndAudit(t *testing.T) {
	e := setup(t)
	publishAgentApp(t, e)
	raw, tok, err := e.svc.CreateAPIToken(ctx, e.users["member"].ID, e.wsA.ID, "agent-read", []string{"agent:read", "apps:read", "apps:execute"}, 0)
	must(t, err)
	c := e.anon()
	c.bearer = raw
	tools := toolNames(t, c)
	if !tools["tasks__list_tasks"] || tools["tasks__add_task"] {
		t.Fatalf("agent:read tools: %v", tools)
	}
	if st := c.do("POST", "/api/v1/workspaces/ws-a/agent/call", map[string]any{"app": "tasks", "kind": "action", "id": "add_task", "args": map[string]any{"title": "x"}}, nil); st != 404 {
		t.Fatalf("agent:read action: %d", st)
	}
	if st := c.do("POST", "/api/v1/workspaces/ws-a/agent/call", map[string]any{"app": "tasks", "kind": "query", "id": "list_tasks"}, nil); st != 200 {
		t.Fatalf("agent:read query: %d", st)
	}
	var audit struct {
		Items []struct {
			Action string         `json:"action"`
			Meta   map[string]any `json:"meta"`
		} `json:"items"`
	}
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/audit?event=agent.call&limit=10", nil, &audit); st != 200 {
		t.Fatalf("audit: %d", st)
	}
	if len(audit.Items) == 0 || audit.Items[0].Meta["token_id"] != tok.ID {
		t.Fatalf("audit: %+v", audit.Items)
	}
	if audit.Items[0].Action != "agent.call" || audit.Items[0].Meta["app"] != "tasks" || audit.Items[0].Meta["id"] != "list_tasks" {
		t.Fatalf("audit target: %+v", audit.Items[0])
	}
}

func TestPublishReportsCanManage(t *testing.T) {
	e := setup(t)
	adminPerms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	builderPerms, _ := rbac.Effective(ctx, e.svc.DB, e.users["builder"].ID, e.wsA.ID)
	res, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(agentAppYAML),
		Bundle: []byte("export default function A(){return null}"), ActorID: e.users["admin"].ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	if res.App == nil || !res.App.CanManage {
		t.Fatalf("admin can_manage: %+v", res.App)
	}
	res, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(agentAppYAML),
		Bundle: []byte("export default function A(){return null}"), ActorID: e.users["builder"].ID, Perms: builderPerms, Trigger: "test"})
	must(t, err)
	if res.App == nil || res.App.CanManage {
		t.Fatalf("builder can_manage on someone else's app: %+v", res.App)
	}
	yaml := strings.Replace(agentAppYAML, "slug: tasks", "slug: own-app", 1)
	res, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml),
		Bundle: []byte("export default function A(){return null}"), ActorID: e.users["builder"].ID, Perms: builderPerms, Trigger: "test"})
	must(t, err)
	if res.App == nil || !res.App.CanManage {
		t.Fatalf("builder can_manage on own app: %+v", res.App)
	}
}

func TestAgentToolsRequirePermission(t *testing.T) {
	e := setup(t)
	// An outsider is not a member of ws-a.
	if st := e.login("outsider").do("GET", "/api/v1/workspaces/ws-a/agent/tools", nil, nil); st != 404 && st != 403 {
		t.Fatalf("outsider tools: %d", st)
	}
}
