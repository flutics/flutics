package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func mcpCallTool(t *testing.T, e *env, access string, tool string, args map[string]any) (string, bool) {
	t.Helper()
	body := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": tool, "arguments": args},
	}
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(string(b)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+access)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("mcp %s: %d %s", tool, resp.StatusCode, raw)
	}
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, raw)
	}
	text := ""
	if len(out.Result.Content) > 0 {
		text = out.Result.Content[0].Text
	}
	return text, out.Result.IsError
}

func TestOAuthTokenAcrossWorkspaces(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddMember(ctx, e.wsB.ID, e.users["owner"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", e.users["owner"].ID, []string{e.svc.BuiltinRoleID(ctx, "Admin")}))

	owner := e.login("owner")
	clientID := registerTestClient(t, e)
	access, _ := oauthTokenPair(t, e, owner, clientID, strings.Join(core.DefaultMCPOAuthScopes, " "))

	if out, isErr := mcpCallTool(t, e, access, "list_apps", map[string]any{"workspace": "ws-a"}); isErr || !strings.Contains(out, "fixture-crm") {
		t.Fatalf("ws-a list_apps: isErr=%v out=%s", isErr, out)
	}
	if out, isErr := mcpCallTool(t, e, access, "list_apps", map[string]any{"workspace": "ws-b"}); isErr {
		t.Fatalf("ws-b list_apps: %s", out)
	}
}

func TestOAuthTokenRejectsForeignWorkspace(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	clientID := registerTestClient(t, e)
	access, _ := oauthTokenPair(t, e, viewer, clientID, "apps:read")

	out, isErr := mcpCallTool(t, e, access, "list_apps", map[string]any{"workspace": "ws-b"})
	if !isErr {
		t.Fatalf("foreign workspace: expected tool error, got %s", out)
	}
}

func TestOAuthReauthorizeUpdatesScopes(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	clientID := registerTestClient(t, e)

	narrow, _ := oauthTokenPair(t, e, owner, clientID, "apps:read")
	if out, isErr := mcpCallTool(t, e, narrow, "publish_app", map[string]any{"workspace": "ws-a", "manifest": "x"}); !isErr {
		t.Fatalf("narrow token publish: expected error, got %s", out)
	}

	broad, _ := oauthTokenPair(t, e, owner, clientID, strings.Join(core.DefaultMCPOAuthScopes, " "))
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+narrow)
	resp, _ := http.DefaultClient.Do(r)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("revoked narrow token: want 401, got %d", resp.StatusCode)
	}
	if out, isErr := mcpCallTool(t, e, broad, "list_apps", map[string]any{"workspace": "ws-a"}); isErr {
		t.Fatalf("broad token list: %s", out)
	}
}

func TestOAuthLegacyWorkspaceBoundTokenStillWorks(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddMember(ctx, e.wsB.ID, e.users["owner"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", e.users["owner"].ID, []string{e.svc.BuiltinRoleID(ctx, "Admin")}))

	owner := e.login("owner")
	clientID := registerTestClient(t, e)
	access, _ := oauthTokenPair(t, e, owner, clientID, "apps:read")
	tag, err := e.svc.DB.Exec(ctx, `update meadow.oauth_access_tokens set workspace_id = $1 where prefix = $2`, e.wsA.ID, access[:12])
	must(t, err)
	if tag.RowsAffected() == 0 {
		t.Fatal("no token updated")
	}

	if out, isErr := mcpCallTool(t, e, access, "list_apps", map[string]any{"workspace": "ws-b"}); isErr {
		t.Fatalf("legacy bound token should reach any member workspace: %s", out)
	}
}
