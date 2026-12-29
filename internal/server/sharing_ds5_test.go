package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func TestSharedUserOptedInActionHTTP(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	yaml := strings.Replace(shareScopeAppYAML, "slug: share-scope", "slug: shared-http", 1)
	adminPerms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/shared-http/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share grant: %d", st)
	}
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/shared-http/actions/add_secret",
		map[string]any{"args": map[string]any{"label": "x"}}, nil); st != 403 {
		t.Fatalf("non-opted action: %d", st)
	}
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/shared-http/actions/add_item",
		map[string]any{"args": map[string]any{"label": "y"}}, nil); st != 200 {
		t.Fatalf("opted-in action: %d", st)
	}
}

func TestSharedPrincipalAgentTools(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	yaml := strings.Replace(shareScopeAppYAML, "slug: share-scope", "slug: shared-mcp", 1)
	adminPerms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/shared-mcp/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share grant: %d", st)
	}
	var tools map[string]any
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/agent/tools?tools=apps", nil, &tools); st != 200 {
		t.Fatalf("shared agent tools: %d", st)
	}
	raw, _ := json.Marshal(tools)
	if strings.Contains(string(raw), "add_secret") {
		t.Fatalf("non-opted action listed: %s", raw)
	}
	if !strings.Contains(string(raw), "add_item") {
		t.Fatalf("opted action missing: %s", raw)
	}
	var deny map[string]any
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/agent/call",
		map[string]any{"app": "shared-mcp", "kind": "action", "id": "add_secret", "args": map[string]any{"label": "z"}}, &deny); st == 200 {
		t.Fatal("agent call should refuse non-opted action")
	}
}

func TestSharedUserMCP(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	yaml := strings.Replace(shareScopeAppYAML, "slug: share-scope", "slug: shared-mcp-http", 1)
	adminPerms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/shared-mcp-http/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share grant: %d", st)
	}
	var tok struct{ Token string }
	if st := outsider.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp", "workspace": "ws-a", "scopes": []string{"agent:read", "agent:write", "apps:read"}}, &tok); st != 201 {
		t.Fatalf("pat: %d", st)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp?workspace=ws-a&tools=apps", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+tok.Token)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("mcp tools/list: %d %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), "add_secret") {
		t.Fatalf("non-opted action in mcp tools: %s", b)
	}
	if !strings.Contains(string(b), "add_item") {
		t.Fatalf("opted action missing from mcp: %s", b)
	}
}

// shareScopeAppYAML mirrors internal/core/share_allow_shared_test.go
const shareScopeAppYAML = `
manifest: 1
name: Shared scope
slug: share-scope
agent: all
tables:
  items:
    columns:
      label: { type: text, required: true, max_length: 80 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "current_user_kind() = 'internal' or (current_user_kind() = 'shared' and owner_id = current_user_id())"
      insert: "current_user_kind() = 'internal' or (current_user_kind() = 'shared' and owner_id = current_user_id())"
queries:
  - id: list_items
    sql: select id, label from items order by created_at
    rate_limit: 1000/min
actions:
  - id: add_item
    kind: insert_data
    table: items
    args: { label: {} }
    allow_shared: true
    rate_limit: 1000/min
  - id: add_secret
    kind: insert_data
    table: items
    args: { label: {} }
    rate_limit: 1000/min
`
