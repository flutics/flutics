package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/client"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/mcpserver"
	"github.com/meadow-platform/meadow/internal/rbac"
	"github.com/meadow-platform/meadow/internal/seed"
	"github.com/meadow-platform/meadow/internal/server"
	"github.com/meadow-platform/meadow/internal/testdb"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestHomeworkMCP runs homework student queries through the in-process MCP server (real Postgres).
func TestHomeworkMCP(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_hw")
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
	u, err := svc.CreateUser(ctx, org, "teacher@t.test", "Teacher", "correct-horse-1", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS", "ws-a", u.ID)
	must(t, err)
	perms, _ := rbac.Effective(ctx, pool, u.ID, ws.ID)
	for _, slug := range []string{"homework-teacher", "homework"} {
		yaml, err := os.ReadFile("../../examples/" + slug + "/meadow.yaml")
		must(t, err)
		_, err = svc.Publish(ctx, core.PublishInput{
			WorkspaceID: ws.ID, ManifestYAML: yaml, Bundle: []byte("export default {}"),
			ActorID: u.ID, Perms: perms, Trigger: "test",
		})
		must(t, err)
	}
	hw, _ := svc.FindApp(ctx, "homework")
	detail, _ := svc.GetApp(ctx, ws.ID, hw.Slug)
	_, err = svc.SetAppAudience(ctx, ws.ID, hw.ID, u.ID, detail.Manifest, core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	must(t, seed.SeedHomeworkDemo(ctx, svc, ws.ID, u.ID))

	tok, _, _, err := client.New(&client.Config{URL: srv.URL}).Login("teacher@t.test", "correct-horse-1", "")
	must(t, err)
	api := client.New(&client.Config{URL: srv.URL, Token: tok, Workspace: "ws-a"})
	s := mcpserver.NewRemote("test", api, nil)
	t1, t2 := mcp.NewInMemoryTransports()
	_, err = s.Connect(context.Background(), t1, nil)
	must(t, err)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, t2, nil)
	must(t, err)
	defer cs.Close()

	call := func(name string, args map[string]any) string {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		must(t, err)
		txt := r.Content[0].(*mcp.TextContent).Text
		if r.IsError {
			t.Fatalf("%s: %s", name, txt)
		}
		return txt
	}
	out := call("run_query", map[string]any{
		"workspace": "ws-a", "app": "homework-teacher", "id": "home",
	})
	if !strings.Contains(out, "Photosynthesis check-in") {
		t.Fatalf("MCP dashboard: %s", out)
	}
	// Student anonymous flow is covered in internal/server homework E2E tests (HTTP app token).
	_ = seed.HomeworkDemoToken
}
