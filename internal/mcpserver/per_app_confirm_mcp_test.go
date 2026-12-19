package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/mcpserver"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestMCPPerAppConfirm covers tools=apps mode: optional confirm on Confirm tools,
// preconfirmed calls without elicitation, and per-app confirmation hints.
func TestMCPPerAppConfirm(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_per_app_confirm")
	cfg.DisableRateLimit = true
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg.PublicURL, cfg.ContentURL, cfg.InsecureCookies, cfg.MCPEnabled = srv.URL, "http://content.test", true, true
	svc := core.New(pool, st, cfg)
	svc.Limiter.Disabled = true
	mux.Handle("/", server.New(svc).Handler())

	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner@c.test", "Owner", "correct-horse-1", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "Team", "team", owner.ID)
	must(t, err)
	perms, err := rbac.Effective(ctx, svc.DB, owner.ID, ws.ID)
	must(t, err)
	_, err = svc.Publish(ctx, core.PublishInput{
		WorkspaceID: ws.ID, ManifestYAML: []byte(confirmDeskYAML),
		Bundle: []byte("export default function App(){return null}"), ActorID: owner.ID, Perms: perms, Trigger: "test",
	})
	must(t, err)

	tok, _, _, err := client.New(&client.Config{URL: srv.URL}).Login(owner.Email, "correct-horse-1", "")
	must(t, err)

	connectAppsHTTP := func() *mcp.ClientSession {
		t.Helper()
		tr := &mcp.StreamableClientTransport{
			Endpoint: srv.URL + "/mcp?workspace=team&tools=apps", HTTPClient: &http.Client{Transport: bearer{tok}},
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, tr, nil)
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	callOn := func(cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
		t.Helper()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return err.Error(), true
		}
		if r.NeedsInput() {
			return "confirm=true", true
		}
		return r.Content[0].(*mcp.TextContent).Text, r.IsError
	}

	cs := connectAppsHTTP()
	listed := map[string]*mcp.Tool{}
	for tool, err := range cs.Tools(ctx, nil) {
		must(t, err)
		listed[tool.Name] = tool
	}
	for _, name := range []string{"run_action", "run_query"} {
		if listed[name] != nil {
			t.Fatalf("tools=apps registered generic tool %s", name)
		}
	}
	toolSchemaProps := func(tool *mcp.Tool) map[string]*jsonschema.Schema {
		t.Helper()
		if tool == nil || tool.InputSchema == nil {
			return nil
		}
		b, err := json.Marshal(tool.InputSchema)
		must(t, err)
		var s jsonschema.Schema
		must(t, json.Unmarshal(b, &s))
		return s.Properties
	}
	confirmProp := func(tool *mcp.Tool) *jsonschema.Schema {
		props := toolSchemaProps(tool)
		if props == nil {
			return nil
		}
		return props["confirm"]
	}
	if p := confirmProp(listed["confirm-desk__drop_note"]); p == nil || p.Type != "boolean" ||
		!strings.Contains(p.Description, "explicitly agreed") {
		t.Fatalf("drop_note schema confirm: %+v", p)
	}
	if confirmProp(listed["confirm-desk__add_note"]) != nil {
		t.Fatal("add_note should not expose confirm in schema")
	}

	// Upstream tool list schema unchanged (no confirm on shared definition).
	api := client.New(&client.Config{URL: srv.URL, Token: tok, Workspace: "team"})
	toolList, err := api.AgentTools("team", "apps")
	must(t, err)
	for _, at := range toolList.Tools {
		if at.ID != "drop_note" {
			continue
		}
		if at.InputSchema != nil && at.InputSchema.Properties != nil && at.InputSchema.Properties["confirm"] != nil {
			t.Fatal("shared AgentTools schema was mutated with confirm")
		}
	}

	add := func(title string) {
		t.Helper()
		out, isErr := callOn(cs, "confirm-desk__add_note", map[string]any{"title": title})
		if isErr {
			t.Fatalf("add %q: %s", title, out)
		}
	}
	add("to-delete")

	var listedRows struct {
		Rows []map[string]any
	}
	out, _ := callOn(cs, "confirm-desk__notes", nil)
	must(t, json.Unmarshal([]byte(out), &listedRows))
	var id string
	for _, row := range listedRows.Rows {
		if row["title"] == "to-delete" {
			id = row["id"].(string)
			break
		}
	}
	if id == "" {
		t.Fatal("missing to-delete row")
	}

	delArgs := map[string]any{"id": id}
	errOut, isErr := callOn(cs, "confirm-desk__drop_note", delArgs)
	if !isErr || !strings.Contains(errOut, "confirm=true") || strings.Contains(errOut, "run_action") ||
		!strings.Contains(errOut, "confirm-desk__drop_note") {
		t.Fatalf("delete without confirm: %q", errOut)
	}

	delArgs["confirm"] = true
	if out, isErr = callOn(cs, "confirm-desk__drop_note", delArgs); isErr {
		t.Fatalf("delete with confirm: %s", out)
	}

	// confirm=true must not bypass elicitation on clients that support it.
	add("no-bypass")
	out, _ = callOn(cs, "confirm-desk__notes", nil)
	must(t, json.Unmarshal([]byte(out), &listedRows))
	id = ""
	for _, row := range listedRows.Rows {
		if row["title"] == "no-bypass" {
			id = row["id"].(string)
			break
		}
	}
	api = client.New(&client.Config{URL: srv.URL, Token: tok, Workspace: "team"})
	eliciting := func() *mcp.ClientSession {
		t.Helper()
		srvMCP := mcpserver.NewRemote("test", api, nil, "team", "apps")
		t1, t2 := mcp.NewInMemoryTransports()
		_, err := srvMCP.Connect(ctx, t1, nil)
		must(t, err)
		opts := &mcp.ClientOptions{
			ElicitationHandler: func(_ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				return &mcp.ElicitResult{Action: "decline"}, nil
			},
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, opts).Connect(ctx, t2, nil)
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	elicitCS := eliciting()
	if out, isErr = callOn(elicitCS, "confirm-desk__drop_note", map[string]any{"id": id, "confirm": true}); !isErr ||
		!strings.Contains(out, "cancelled") {
		t.Fatalf("eliciting client with confirm=true: error=%v %q", isErr, out)
	}
}
