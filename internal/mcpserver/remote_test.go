package mcpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/scaffold"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/flutics/flutics/internal/typecheck"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearer struct{ tok string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.tok != "" {
		r.Header.Set("Authorization", "Bearer "+b.tok)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// TestRemoteMCPOverHTTP drives /mcp on two flutics-server instances that share
// one database: tools work with a PAT, permissions are the API's, nothing
// touches the server's filesystem, and the stateless transport lets any
// instance answer any request.
func TestRemoteMCPOverHTTP(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_remote")
	cfg.DisableRateLimit = true
	instances := []*httptest.Server{}
	var svc *core.Service
	for i := 0; i < 2; i++ {
		mux := http.NewServeMux()
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		c := cfg
		c.PublicURL, c.ContentURL, c.InsecureCookies, c.MCPEnabled = srv.URL, "http://content.test", true, true
		svc = core.New(pool, st, c)
		svc.Limiter.Disabled = true
		mux.Handle("/", server.New(svc).Handler())
		instances = append(instances, srv)
	}
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	dev, err := svc.CreateUser(ctx, org, "dev@t.test", "Dev", "correct-horse-1", "local", nil)
	must(t, err)
	_, err = svc.CreateWorkspace(ctx, org, "Team", "team", dev.ID)
	must(t, err)
	viewer, err := svc.CreateUser(ctx, org, "viewer@t.test", "Viewer", "correct-horse-1", "local", nil)
	must(t, err)
	ws, _ := svc.GetWorkspace(ctx, "team")
	must(t, svc.AddMember(ctx, ws.ID, viewer.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", viewer.ID, []string{svc.BuiltinRoleID(ctx, "Viewer")}))
	login := func(email string) string {
		tok, _, _, err := client.New(&client.Config{URL: instances[0].URL}).Login(email, "correct-horse-1", "")
		must(t, err)
		return tok
	}
	devTok, viewerTok := login("dev@t.test"), login("viewer@t.test")

	connect := func(srv *httptest.Server, tok string) (*mcp.ClientSession, error) {
		tr := &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer{tok}}}
		return mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, tr, nil)
	}
	call := func(cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
		t.Helper()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		must(t, err)
		return r.Content[0].(*mcp.TextContent).Text, r.IsError
	}

	// No token, a bad token: 401 before any MCP processing.
	for _, tok := range []string{"", "flt_pat_nope"} {
		if _, err := connect(instances[0], tok); err == nil {
			t.Fatalf("connect with token %q succeeded", tok)
		}
		r, _ := http.NewRequest("POST", instances[0].URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(r)
		must(t, err)
		resp.Body.Close()
		if resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") == "" {
			t.Fatalf("token %q: %d", tok, resp.StatusCode)
		}
	}
	// A foreign Origin without a bearer token is rejected; bearer-only cross-origin is allowed for remote MCP clients.
	r, _ := http.NewRequest("POST", instances[0].URL+"/mcp", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(r)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("foreign origin without token: %d", resp.StatusCode)
	}
	r2, _ := http.NewRequest("POST", instances[0].URL+"/mcp", strings.NewReader(`{}`))
	r2.Header.Set("Authorization", "Bearer "+devTok)
	r2.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(r2)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode == 403 {
		t.Fatalf("foreign origin with bearer should not be forbidden")
	}

	// Initialize on instance A, then use instance B for the same conversation:
	// the transport is stateless.
	a, err := connect(instances[0], devTok)
	must(t, err)
	defer a.Close()
	if caps := a.InitializeResult().Capabilities; caps.Tools == nil || caps.Tools.ListChanged {
		t.Fatalf("stateless /mcp must not advertise tools listChanged: %+v", caps.Tools)
	}
	b, err := connect(instances[1], devTok)
	must(t, err)
	defer b.Close()
	tools := map[string]bool{}
	for tool, err := range b.Tools(ctx, nil) {
		must(t, err)
		tools[tool.Name] = true
	}
	if len(tools) != 18 || !tools["query_metrics"] || !tools["upload_file"] || !tools["publish_app"] || !tools["apply_config"] || !tools["run_query"] || !tools["search_apps"] || !tools["describe_app"] {
		t.Fatalf("tools %v", tools)
	}
	files, err := scaffold.Files("remote-notes", "", "")
	must(t, err)
	man := files["flutics.yaml"] + "\nagent: all\n"
	src := map[string]string{}
	for p, c := range files {
		if strings.HasPrefix(p, "src/") {
			src[p] = c
		}
	}
	if out, isErr := call(a, "publish_app", map[string]any{"workspace": "team", "manifest": man, "files": src}); isErr {
		t.Fatalf("publish: %s", out)
	}
	if out, isErr := call(b, "run_action", map[string]any{"workspace": "team", "app": "remote-notes", "id": "create_item", "args": map[string]any{"title": "via http"}}); isErr {
		t.Fatalf("action: %s", out)
	}
	out, _ := call(a, "run_query", map[string]any{"workspace": "team", "app": "remote-notes", "id": "list_items"})
	if !strings.Contains(out, "via http") {
		t.Fatalf("query: %s", out)
	}
	// Publishing changes the tool list: the per-app tool appears on the next
	// tools/list, and describe_app returns its schema.
	tools = map[string]bool{}
	for tool, err := range a.Tools(ctx, nil) {
		must(t, err)
		tools[tool.Name] = true
	}
	if !tools["remote-notes__list_items"] || !tools["remote-notes__create_item"] {
		t.Fatalf("per-app tools missing: %v", tools)
	}
	if out, isErr := call(a, "remote-notes__list_items", nil); isErr || !strings.Contains(out, "via http") {
		t.Fatalf("per-app tool: %s", out)
	}
	desc, _ := call(a, "describe_app", map[string]any{"workspace": "team", "slug": "remote-notes"})
	if !strings.Contains(desc, "remote-notes__list_items") || strings.Contains(desc, "select i.id") {
		t.Fatalf("describe_app leaked SQL or missed tools: %s", desc)
	}
	var wss []map[string]any
	out, _ = call(b, "list_workspaces", nil)
	json.Unmarshal([]byte(out), &wss)
	if len(wss) != 1 {
		t.Fatalf("workspaces: %s", out)
	}

	// The server's filesystem is out of reach: the tools do not offer dir, and
	// passing it anyway is refused.
	for tool, err := range a.Tools(ctx, nil) {
		must(t, err)
		b, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(string(b), `"dir"`) || strings.Contains(string(b), "CLI") {
			t.Fatalf("%s schema over HTTP: %s", tool.Name, b)
		}
	}
	for name, args := range map[string]map[string]any{
		"scaffold_app":      {"slug": "x-app", "dir": t.TempDir()},
		"validate_manifest": {"manifest": "manifest: 1\nname: Remote\nslug: remote-ok\nversion: 0.1.0\n", "dir": t.TempDir()},
		"publish_app":       {"workspace": "team", "dir": "/tmp"},
	} {
		r, err := a.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && !r.IsError {
			t.Fatalf("%s with dir accepted: %v", name, r.Content)
		}
	}

	// A token bound to one workspace with narrow scopes lists only that
	// workspace and only the permissions it can use.
	_, err = svc.CreateWorkspace(ctx, org, "Other", "other", dev.ID)
	must(t, err)
	out, _ = call(a, "list_workspaces", nil)
	json.Unmarshal([]byte(out), &wss)
	if len(wss) != 2 {
		t.Fatalf("unbound token workspaces: %s", out)
	}
	boundTok, _, err := svc.CreateAPIToken(ctx, dev.ID, ws.ID, "bound", []string{"apps:read", "apps:execute"}, 0)
	must(t, err)
	bound, err := connect(instances[0], boundTok)
	must(t, err)
	defer bound.Close()
	out, _ = call(bound, "list_workspaces", nil)
	wss = nil
	json.Unmarshal([]byte(out), &wss)
	if len(wss) != 1 || wss[0]["slug"] != "team" || fmt.Sprint(wss[0]["permissions"]) != "[apps:execute apps:read]" {
		t.Fatalf("bound token workspaces: %s", out)
	}
	if out, isErr := call(bound, "list_apps", map[string]any{"workspace": "other"}); !isErr {
		t.Fatalf("bound token listed another workspace: %s", out)
	}
	if out, isErr := call(a, "publish_app", map[string]any{"workspace": "team", "manifest": man,
		"files": map[string]string{"src/main.tsx": `import x from '../../../../etc/passwd'; export default x`}}); !isErr {
		t.Fatalf("escaping import accepted: %s", out)
	}

	// RBAC is the API's: a viewer can read but not publish.
	v, err := connect(instances[1], viewerTok)
	must(t, err)
	defer v.Close()
	if out, isErr := call(v, "list_apps", map[string]any{"workspace": "team"}); isErr || !strings.Contains(out, "remote-notes") {
		t.Fatalf("viewer list_apps: %s", out)
	}
	if out, isErr := call(v, "publish_app", map[string]any{"workspace": "team", "manifest": man, "files": src}); !isErr || !strings.Contains(out, "permission") {
		t.Fatalf("viewer publish: %v %s", isErr, out)
	}

	out, _ = call(a, "validate_manifest", map[string]any{"manifest": "manifest: 1\nname: Remote\nslug: remote-val\nversion: 0.1.0\n"})
	var valRep map[string]any
	json.Unmarshal([]byte(out), &valRep)
	if valRep["ok"] != true || !mcpWarningsContain(valRep["warnings"], typecheck.FrontendUncheckedMessage) {
		t.Fatalf("remote validate unchecked warning: %s", out)
	}
	uncheckedFiles, err := scaffold.Files("unchecked-http", "", "")
	must(t, err)
	pubMan := uncheckedFiles["flutics.yaml"] + "\nagent: all\n"
	pubSrc := map[string]string{}
	for p, c := range uncheckedFiles {
		if strings.HasPrefix(p, "src/") {
			pubSrc[p] = c
		}
	}
	pubOut, isErr := call(a, "publish_app", map[string]any{
		"workspace": "team",
		"manifest":  pubMan,
		"files":     pubSrc,
		"dry_run":   true,
	})
	if isErr {
		t.Fatalf("publish dry_run: %s", pubOut)
	}
	var pubRep map[string]any
	json.Unmarshal([]byte(pubOut), &pubRep)
	pubVal, _ := pubRep["validation"].(map[string]any)
	if !mcpWarningsContain(pubVal["warnings"], typecheck.FrontendUncheckedMessage) {
		t.Fatalf("remote publish unchecked warning: %s", pubOut)
	}
	schemaOnly, isErr := call(a, "publish_app", map[string]any{
		"workspace": "team",
		"manifest":  "manifest: 1\nname: Schema\nslug: schema-only-http\nversion: 0.1.0\n",
		"dry_run":   true,
	})
	if isErr {
		t.Fatalf("schema-only publish: %s", schemaOnly)
	}
	json.Unmarshal([]byte(schemaOnly), &pubRep)
	pubVal, _ = pubRep["validation"].(map[string]any)
	if mcpWarningsContain(pubVal["warnings"], typecheck.FrontendUncheckedMessage) {
		t.Fatalf("unexpected unchecked warning without files: %s", schemaOnly)
	}
}

func TestRemoteMCPDisabled(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_remote")
	cfg.MCPEnabled = false
	svc := core.New(pool, st, cfg)
	srv := httptest.NewServer(server.New(svc).Handler())
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("disabled /mcp: %d", resp.StatusCode)
	}
}
