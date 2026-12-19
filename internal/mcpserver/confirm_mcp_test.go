package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const confirmDeskYAML = `
manifest: 1
name: Confirm Desk
slug: confirm-desk
toolchain: "2026.10"
agent: all
tables:
  notes:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
      delete: "created_by = current_user_id()"
queries:
  - id: notes
    sql: "select id, title from notes order by title, id"
actions:
  - id: add_note
    kind: insert_data
    table: notes
    args: { title: {} }
  - id: drop_note
    kind: delete_data
    table: notes
    agent: { enabled: true, confirm: true }
    args: { id: {} }
`

// TestMCPConfirmBulkImport covers MCP clients with and without elicitation,
// confirm=true on run_action, burst inserts, and import_csv.
func TestMCPConfirmBulkImport(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_confirm")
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
	api := client.New(&client.Config{URL: srv.URL, Token: tok, Workspace: "team"})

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
	connectHTTP := func() *mcp.ClientSession {
		t.Helper()
		tr := &mcp.StreamableClientTransport{
			Endpoint: srv.URL + "/mcp?workspace=team&tools=generic", HTTPClient: &http.Client{Transport: bearer{tok}},
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, tr, nil)
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	// Stateful in-memory transport: remote /mcp is stateless and cannot elicit.
	connectMem := func(opts *mcp.ClientOptions) *mcp.ClientSession {
		t.Helper()
		srvMCP := mcpserver.NewRemote("test", api, nil, "team", "generic")
		t1, t2 := mcp.NewInMemoryTransports()
		_, err := srvMCP.Connect(ctx, t1, nil)
		must(t, err)
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, opts).Connect(ctx, t2, nil)
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	noteCount := func(cs *mcp.ClientSession) int {
		t.Helper()
		out, isErr := callOn(cs, "run_query", map[string]any{"app": "confirm-desk", "id": "notes"})
		if isErr {
			t.Fatalf("notes query: %s", out)
		}
		var res struct {
			RowCount int `json:"row_count"`
			Rows     []map[string]any
		}
		must(t, json.Unmarshal([]byte(out), &res))
		if res.RowCount > 0 {
			return res.RowCount
		}
		return len(res.Rows)
	}
	add := func(cs *mcp.ClientSession, title string) {
		t.Helper()
		out, isErr := callOn(cs, "run_action", map[string]any{
			"app": "confirm-desk", "id": "add_note", "args": map[string]any{"title": title},
		})
		if isErr {
			t.Fatalf("add %q: %s", title, out)
		}
	}

	noElicit := connectHTTP()

	// Burst insert_data calls (no confirmation on inserts).
	for i := range 10 {
		add(noElicit, fmt.Sprintf("item-%d", i))
	}
	if n := noteCount(noElicit); n != 10 {
		t.Fatalf("after burst inserts: %d rows want 10", n)
	}

	// pick one row to delete
	var listed struct {
		Rows []map[string]any
	}
	out, _ := callOn(noElicit, "run_query", map[string]any{"app": "confirm-desk", "id": "notes"})
	must(t, json.Unmarshal([]byte(out), &listed))
	id := listed.Rows[0]["id"].(string)

	del := map[string]any{"app": "confirm-desk", "id": "drop_note", "args": map[string]any{"id": id}}
	errOut, isErr := callOn(noElicit, "run_action", del)
	if !isErr || !strings.Contains(errOut, "confirm=true") {
		t.Fatalf("delete without confirm: want confirm=true hint, got error=%v %q", isErr, errOut)
	}
	if noteCount(noElicit) != 10 {
		t.Fatal("failed delete should not remove the row")
	}
	del["confirm"] = true
	if out, isErr = callOn(noElicit, "run_action", del); isErr {
		t.Fatalf("delete with confirm: %s", out)
	}
	if noteCount(noElicit) != 9 {
		t.Fatalf("after delete: %d rows want 9", noteCount(noElicit))
	}

	accepting := connectMem(&mcp.ClientOptions{
		ElicitationHandler: func(_ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": true}}, nil
		},
	})
	add(accepting, "elicited")
	out, _ = callOn(accepting, "run_query", map[string]any{"app": "confirm-desk", "id": "notes"})
	must(t, json.Unmarshal([]byte(out), &listed))
	var elicitID string
	for _, row := range listed.Rows {
		if row["title"] == "elicited" {
			elicitID = row["id"].(string)
			break
		}
	}
	if elicitID == "" {
		t.Fatal("missing elicited row")
	}
	if out, isErr = callOn(accepting, "run_action", map[string]any{
		"app": "confirm-desk", "id": "drop_note", "args": map[string]any{"id": elicitID},
	}); isErr {
		t.Fatalf("elicitation accept should delete: %q", out)
	}

	add(noElicit, "to-decline")
	out, _ = callOn(noElicit, "run_query", map[string]any{"app": "confirm-desk", "id": "notes"})
	must(t, json.Unmarshal([]byte(out), &listed))
	var declineID string
	for _, row := range listed.Rows {
		if row["title"] == "to-decline" {
			declineID = row["id"].(string)
			break
		}
	}
	if declineID == "" {
		t.Fatal("missing to-decline row")
	}
	declining := connectMem(&mcp.ClientOptions{
		ElicitationHandler: func(_ctx context.Context, _ *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	before := noteCount(declining)
	if out, isErr = callOn(declining, "run_action", map[string]any{
		"app": "confirm-desk", "id": "drop_note", "args": map[string]any{"id": declineID},
	}); !isErr || !strings.Contains(out, "cancelled") {
		t.Fatalf("decline: want cancelled, got error=%v %q", isErr, out)
	}
	if noteCount(declining) != before {
		t.Fatal("declined delete should not remove a row")
	}
	// confirm=true must not bypass the prompt for a client that can elicit.
	if out, isErr = callOn(declining, "run_action", map[string]any{
		"app": "confirm-desk", "id": "drop_note", "args": map[string]any{"id": declineID}, "confirm": true,
	}); !isErr || !strings.Contains(out, "cancelled") {
		t.Fatalf("confirm=true on eliciting client: want cancelled, got error=%v %q", isErr, out)
	}
	if noteCount(declining) != before {
		t.Fatal("confirm=true must not skip elicitation")
	}

	csv := "title\n"
	for i := range 10 {
		csv += fmt.Sprintf("csv-%d\n", i)
	}
	dry, isErr := callOn(noElicit, "import_csv", map[string]any{
		"app": "confirm-desk", "table": "notes", "csv": csv, "dry_run": true,
	})
	if isErr {
		t.Fatalf("import_csv dry_run: %s", dry)
	}
	if !strings.Contains(dry, `"written"`) && !strings.Contains(dry, "written") {
		t.Fatalf("dry_run result: %s", dry)
	}
	imp, isErr := callOn(noElicit, "import_csv", map[string]any{
		"app": "confirm-desk", "table": "notes", "csv": csv,
	})
	if isErr {
		t.Fatalf("import_csv: %s", imp)
	}
	var impRes struct {
		Written int `json:"written"`
	}
	must(t, json.Unmarshal([]byte(imp), &impRes))
	if impRes.Written != 10 {
		t.Fatalf("import_csv written=%d want 10", impRes.Written)
	}
}
