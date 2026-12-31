package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/mcpserver"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCapabilityLinkFixtureMCP(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_link")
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
	must(t, svc.GrantInstanceAdmin(ctx, u.ID, u.ID))
	perms, _ := rbac.Effective(ctx, pool, u.ID, ws.ID)
	for _, slug := range []string{"linkfixture-publisher", "linkfixture"} {
		yaml, err := os.ReadFile("../server/testdata/" + slug + "/flutics.yaml")
		must(t, err)
		yaml = append(yaml, []byte("\nagent: all\n")...)
		_, err = svc.Publish(ctx, core.PublishInput{
			WorkspaceID: ws.ID, ManifestYAML: yaml, Bundle: []byte("export default {}"),
			ActorID: u.ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
		})
		must(t, err)
	}

	tok, _, _, err := client.New(&client.Config{URL: srv.URL}).Login("teacher@t.test", "correct-horse-1", "")
	must(t, err)
	api := client.New(&client.Config{URL: srv.URL, Token: tok, Workspace: "ws-a"})
	s := mcpserver.NewRemote("test", api, nil, "", "")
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
		"workspace": "ws-a", "app": "linkfixture-publisher", "id": "home",
	})
	if !strings.Contains(out, `"rows"`) {
		t.Fatalf("MCP home query: %s", out)
	}
}
