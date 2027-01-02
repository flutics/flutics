package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/mcpserver"
	"github.com/flutics/flutics/internal/scaffold"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/flutics/flutics/internal/typecheck"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// allowAgentWrites opts a scaffolded app into agent actions so the generic
// run_action tool can drive it (actions are opt-in under the default read).
func allowAgentWrites(t *testing.T, dir string) {
	t.Helper()
	p := filepath.Join(dir, "flutics.yaml")
	b, err := os.ReadFile(p)
	must(t, err)
	must(t, os.WriteFile(p, append(b, []byte("\nagent: all\n")...), 0o644))
}

// TestCLIAndMCPPublish drives the same client the CLI uses, then the MCP tools,
// against a real server: login → scaffold → publish → action → query.
func TestCLIAndMCPPublish(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp")
	cfg.DisableRateLimit = true
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cfg.PublicURL, cfg.ContentURL, cfg.InsecureCookies = srv.URL, "http://content.test", true
	svc := core.New(pool, st, cfg)
	svc.Limiter.Disabled = true
	mux.Handle("/", server.New(svc).Handler())
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "dev@t.test", "Dev", "correct-horse-1", "local", nil)
	must(t, err)
	_, err = svc.CreateWorkspace(ctx, org, "Team", "team", u.ID)
	must(t, err)

	// CLI path
	t.Setenv("FLUTICS_CONFIG_DIR", t.TempDir())
	t.Setenv("FLUTICS_URL", "")
	t.Setenv("FLUTICS_TOKEN", "")
	t.Setenv("FLUTICS_WORKSPACE", "")
	c := client.New(&client.Config{URL: srv.URL})
	tok, _, _, err := c.Login("dev@t.test", "correct-horse-1", "")
	must(t, err)
	if !strings.HasPrefix(tok, "flt_pat_") {
		t.Fatalf("unexpected token %q", tok)
	}
	conf := &client.Config{URL: srv.URL, Token: tok, Workspace: "team"}
	must(t, conf.Save())
	c = client.New(conf)
	dir := filepath.Join(t.TempDir(), "todo")
	_, err = scaffold.Write(dir, "todo-list", "", "")
	must(t, err)
	res, err := c.Publish("team", dir, client.PublishOptions{Trigger: "cli"})
	must(t, err)
	if res["version"] != "0.1.0" {
		t.Fatalf("publish result: %v", res)
	}
	_, err = c.Call("team", "todo-list", "actions", "create_item", map[string]any{"title": "first"})
	must(t, err)
	out, err := c.Call("team", "todo-list", "queries", "list_items", nil)
	must(t, err)
	if out["row_count"].(float64) != 1 {
		t.Fatalf("expected 1 row, got %v", out)
	}
	_, err = c.Call("team", "todo-list", "actions", "create_item", map[string]any{"title": "late", "due": "2020-01-31"})
	must(t, err)
	out, err = c.Call("team", "todo-list", "queries", "list_items", map[string]any{"status": "done"})
	must(t, err)
	if out["row_count"].(float64) != 0 {
		t.Fatalf("expected no done items, got %v", out)
	}
	out, err = c.Call("team", "todo-list", "queries", "item_summary", nil)
	must(t, err)
	if got := fmt.Sprint(out["rows"]); got != "[map[done:0 open:2 overdue:1]]" {
		t.Fatalf("item_summary: %s", got)
	}

	// MCP path over an in-memory transport
	s := mcpserver.New("test")
	t1, t2 := mcp.NewInMemoryTransports()
	_, err = s.Connect(ctx, t1, nil)
	must(t, err)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, t2, nil)
	must(t, err)
	defer cs.Close()
	tools := map[string]bool{}
	for tool, err := range cs.Tools(ctx, nil) {
		must(t, err)
		tools[tool.Name] = true
	}
	for _, n := range []string{"get_manifest_schema", "scaffold_app", "validate_manifest", "publish_app", "list_apps", "search_apps", "describe_app", "get_app", "run_query", "run_action", "list_workspaces"} {
		if !tools[n] {
			t.Errorf("missing MCP tool %s", n)
		}
	}
	callTool := func(name string, args map[string]any) string {
		t.Helper()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		must(t, err)
		txt := r.Content[0].(*mcp.TextContent).Text
		if r.IsError {
			t.Fatalf("%s failed: %s", name, txt)
		}
		return txt
	}
	var v map[string]any
	json.Unmarshal([]byte(callTool("validate_manifest", map[string]any{"manifest": "manifest: 1\nname: X\nslug: x\n"})), &v)
	if v["ok"] != false {
		t.Fatalf("invalid manifest reported ok: %v", v)
	}
	manOK := "manifest: 1\nname: X\nslug: x\nversion: 0.1.0\n"
	json.Unmarshal([]byte(callTool("validate_manifest", map[string]any{"manifest": manOK})), &v)
	if !mcpWarningsContain(v["warnings"], typecheck.FrontendUncheckedMessage) {
		t.Fatalf("manifest-only validate missing unchecked warning: %v", v)
	}
	dir2 := filepath.Join(t.TempDir(), "notes")
	callTool("scaffold_app", map[string]any{"slug": "agent-notes", "dir": dir2})
	allowAgentWrites(t, dir2)
	json.Unmarshal([]byte(callTool("validate_manifest", map[string]any{"dir": dir2})), &v)
	if mcpWarningsContain(v["warnings"], typecheck.FrontendUncheckedMessage) {
		t.Fatalf("dir validate should not skip typecheck warning: %v", v)
	}
	callTool("publish_app", map[string]any{"dir": dir2})
	callTool("run_action", map[string]any{"app": "agent-notes", "id": "create_item", "args": map[string]any{"title": "from mcp"}})
	if !strings.Contains(callTool("run_query", map[string]any{"app": "agent-notes", "id": "list_items"}), "from mcp") {
		t.Fatal("query did not return the row created over MCP")
	}
	listOut := callTool("list_apps", nil)
	if !strings.Contains(listOut, "agent-notes") {
		t.Fatal("list_apps misses the published app")
	}
	if !strings.Contains(listOut, "\"url\": \""+srv.URL+"/w/team/apps/") {
		t.Fatalf("list_apps missing shell url: %s", listOut)
	}
	pubOut := callTool("publish_app", map[string]any{"dir": dir2, "dry_run": true})
	if !strings.Contains(pubOut, "\"url\": \""+srv.URL) {
		t.Fatalf("publish_app dry_run missing url: %s", pubOut)
	}

	// query_metrics: list, query and explain over a declared metric.
	dir3 := filepath.Join(t.TempDir(), "kpis")
	callTool("scaffold_app", map[string]any{"slug": "agent-kpis", "dir": dir3})
	must(t, os.WriteFile(filepath.Join(dir3, "flutics.yaml"), []byte(`manifest: 1
name: KPIs
slug: agent-kpis
tables:
  deals:
    columns:
      stage: { type: text, required: true }
    rls: { select: "true", insert: "true" }
semantic:
  models:
    - name: deals
      table: deals
      dimensions: [{ name: stage, type: categorical }]
      measures: [{ name: deal_count, agg: count }]
  metrics:
    - { name: deals_total, type: simple, measure: deal_count, status: certified, description: All deals }
`), 0o644))
	callTool("publish_app", map[string]any{"dir": dir3})
	if out := callTool("query_metrics", map[string]any{"app": "agent-kpis", "op": "list"}); !strings.Contains(out, "deals_total") || !strings.Contains(out, "certified") {
		t.Fatalf("list: %s", out)
	}
	if out := callTool("query_metrics", map[string]any{"app": "agent-kpis", "op": "query", "metrics": []string{"deals_total"}, "group_by": []string{"stage"}}); !strings.Contains(out, "lineage") {
		t.Fatalf("query: %s", out)
	}
	if out := callTool("query_metrics", map[string]any{"app": "agent-kpis", "op": "query", "metrics": []string{"deals_total"}, "pricing": map[string]any{"revenue": "deals_total", "cost": "deals_total", "target_margin": 0.3}}); !strings.Contains(out, "pricing_note") || !strings.Contains(out, "price_change_pct") {
		t.Fatalf("pricing: %s", out)
	}
	if out := callTool("query_metrics", map[string]any{"app": "agent-kpis", "op": "explain", "metrics": []string{"deals_total"}}); !strings.Contains(out, "count(*)") {
		t.Fatalf("explain: %s", out)
	}

	// agent: none hides the metrics from MCP, as it hides queries and actions.
	m, err := os.ReadFile(filepath.Join(dir3, "flutics.yaml"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir3, "flutics.yaml"), []byte(strings.Replace(string(m), "slug: agent-kpis\n", "slug: agent-kpis\nagent: none\n", 1)), 0o644))
	callTool("publish_app", map[string]any{"dir": dir3})
	for _, op := range []string{"list", "query", "explain"} {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "query_metrics", Arguments: map[string]any{"app": "agent-kpis", "op": op, "metrics": []string{"deals_total"}}})
		must(t, err)
		if txt := r.Content[0].(*mcp.TextContent).Text; !r.IsError || !strings.Contains(txt, "agent: none") {
			t.Fatalf("%s with agent: none: error=%v %s", op, r.IsError, txt)
		}
	}
}

func mcpWarningsContain(v any, msg string) bool {
	b, _ := json.Marshal(v)
	return strings.Contains(string(b), msg)
}
