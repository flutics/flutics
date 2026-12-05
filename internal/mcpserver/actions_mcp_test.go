package mcpserver_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flutics/flutics/internal/agenttools"
	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// No app-level agent: setting; the one opted-out action stays hidden under agent: all.
const deskYAML = `
manifest: 1
name: Desk
slug: desk
toolchain: "2026.10"
uploads: { enabled: true }
tables:
  notes:
    columns:
      title: { type: text, required: true }
      kind: { type: enum, values: [memo, task] }
      status: { type: text }
      doc: { type: file }
    rls:
      select: "true"
      insert: "true"
      update: "created_by = current_user_id()"
      delete: "created_by = current_user_id()"
queries:
  - id: notes
    sql: "select id, title, kind, status from notes order by title, id"
actions:
  - id: add_note
    kind: insert_data
    table: notes
    args: { title: {}, kind: { optional: true } }
  - id: edit_note
    kind: merge_data
    table: notes
    args: { id: {}, title: {}, kind: { optional: true }, status: { optional: true, default: open } }
  - id: drop_note
    kind: delete_data
    table: notes
    args: { id: {} }
  - id: ping
    kind: call_webhook
    request: { method: POST, url: "WEBHOOK_URL", body: { who: "{{user.email}}" } }
    args: { reason: { type: text } }
  - id: add_pair
    kind: transaction
    args: { title: { type: text, required: true } }
    mutations:
      - kind: insert
        table: notes
        args: { title: ":title" }
  - id: attach
    kind: insert_data
    table: notes
    args:
      title: {}
      doc: { type: file, mime_types: [text/plain], extensions: [txt], max_bytes: 8388608, allow_internal: true }
  - id: leads_only
    kind: insert_data
    table: notes
    require: leads
    args: { title: {} }
  - id: humans_only
    kind: insert_data
    table: notes
    agent: false
    args: { title: {} }
`

// TestEveryActionKindOverMCP checks that an app with no agent setting is
// read-only over /mcp, then calls each action kind under agent: all and checks
// that RBAC, group requirements, token scopes, agent: false and row level
// security still refuse what they should.
func TestEveryActionKindOverMCP(t *testing.T) {
	var hooks atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		hooks.Add(1)
	}))
	defer hook.Close()

	pool, cfg, st := testdb.Open(t, "mcp_actions")
	cfg.DisableRateLimit = true
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	cfg.PublicURL, cfg.ContentURL, cfg.InsecureCookies, cfg.MCPEnabled = srv.URL, "http://content.test", true, true
	cfg.WebhookAllow = []string{"127.0.0.1"}
	svc := core.New(pool, st, cfg)
	svc.Limiter.Disabled = true
	mux.Handle("/", server.New(svc).Handler())

	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	user := func(email, name string) *core.User {
		u, err := svc.CreateUser(ctx, org, email, name, "correct-horse-1", "local", nil)
		must(t, err)
		return u
	}
	owner := user("owner@t.test", "Owner")
	ws, err := svc.CreateWorkspace(ctx, org, "Team", "team", owner.ID)
	must(t, err)
	other, viewer := user("other@t.test", "Other"), user("viewer@t.test", "Viewer")
	for u, role := range map[*core.User]string{other: "Member", viewer: "Viewer"} {
		must(t, svc.AddMember(ctx, ws.ID, u.ID, "local"))
		must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{svc.BuiltinRoleID(ctx, role)}))
	}
	perms, err := rbac.Effective(ctx, svc.DB, owner.ID, ws.ID)
	must(t, err)
	connectTo := func(query string, u *core.User, scopes ...string) *mcp.ClientSession {
		var tok string
		if len(scopes) == 0 {
			tok, _, _, err = client.New(&client.Config{URL: srv.URL}).Login(u.Email, "correct-horse-1", "")
		} else {
			tok, _, err = svc.CreateAPIToken(ctx, u.ID, ws.ID, "scoped", scopes, 0)
		}
		must(t, err)
		tr := &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp?workspace=team" + query, HTTPClient: &http.Client{Transport: bearer{tok}}}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, tr, nil)
		must(t, err)
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	connect := func(u *core.User, scopes ...string) *mcp.ClientSession {
		return connectTo("&tools=apps", u, scopes...)
	}
	call := func(cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
		t.Helper()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return err.Error(), true
		}
		return r.Content[0].(*mcp.TextContent).Text, r.IsError
	}
	allowed := func(cs *mcp.ClientSession, name string, args map[string]any) string {
		t.Helper()
		out, isErr := call(cs, name, args)
		if isErr {
			t.Fatalf("%s %v refused: %s", name, args, out)
		}
		return out
	}
	refused := func(cs *mcp.ClientSession, name string, args map[string]any, why string) {
		t.Helper()
		out, isErr := call(cs, name, args)
		if !isErr || !strings.Contains(out, why) {
			t.Fatalf("%s %v: want refusal containing %q, got error=%v %s", name, args, why, isErr, out)
		}
	}
	tools := func(cs *mcp.ClientSession) map[string]*mcp.Tool {
		out := map[string]*mcp.Tool{}
		for tool, err := range cs.Tools(ctx, nil) {
			must(t, err)
			out[tool.Name] = tool
		}
		return out
	}
	noteID := func(cs *mcp.ClientSession, title string) string {
		t.Helper()
		var res struct{ Rows []map[string]any }
		must(t, json.Unmarshal([]byte(allowed(cs, "desk__notes", nil)), &res))
		for _, row := range res.Rows {
			if row["title"] == title {
				return row["id"].(string)
			}
		}
		t.Fatalf("no note %q in %v", title, res.Rows)
		return ""
	}

	// Past the per-app tool cap, ?tools=apps still lists everything and
	// describe_app still finds an unpinned app.
	big := "manifest: 1\nname: Big\nslug: big\ntoolchain: \"2026.10\"\nqueries:\n"
	for i := range agenttools.MaxPerAppTools {
		big += fmt.Sprintf("  - { id: q%d, sql: \"select %d as n\" }\n", i, i)
	}
	publish := func(manifest string) {
		t.Helper()
		_, err := svc.Publish(ctx, core.PublishInput{
			WorkspaceID: ws.ID, ManifestYAML: []byte(manifest),
			Bundle: []byte("export default function App(){return null}"), ActorID: owner.ID, Perms: perms, Trigger: "test",
		})
		must(t, err)
	}
	desk := strings.Replace(deskYAML, "WEBHOOK_URL", hook.URL, 1)
	publish(desk)

	unset, unsetGeneric := connect(owner), connectTo("", owner)
	allowed(unset, "desk__notes", nil)
	for name := range tools(unset) {
		if strings.HasPrefix(name, "desk__") && name != "desk__notes" {
			t.Fatalf("no agent setting listed an action: %s", name)
		}
	}
	for _, id := range []string{"add_note", "edit_note", "drop_note", "ping", "add_pair", "attach"} {
		refused(unsetGeneric, "run_action", map[string]any{"app": "desk", "id": id, "args": map[string]any{"title": "no"}}, "not exposed")
	}
	refused(unsetGeneric, "upload_file", map[string]any{"app": "desk", "action": "attach", "field": "doc", "filename": "a.txt", "content_base64": "aGk="}, "not exposed")
	if hooks.Load() != 0 {
		t.Fatalf("webhook ran without an agent setting")
	}

	publish(desk + "agent: all\n")
	publish(big)

	own := connectTo("", owner)
	if tools(own)["desk__add_note"] != nil {
		t.Fatal("default mode listed an unpinned app past the cap")
	}
	allowed(own, "describe_app", map[string]any{"slug": "desk"})
	own = connect(owner)
	generic := connectTo("", owner)
	listed := tools(own)
	for name, destructive := range map[string]bool{
		"desk__add_note": false, "desk__edit_note": true, "desk__drop_note": true,
		"desk__ping": true, "desk__add_pair": true, "desk__attach": false,
	} {
		tool := listed[name]
		if tool == nil || tool.Annotations == nil || tool.Annotations.ReadOnlyHint ||
			tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != destructive {
			t.Fatalf("%s: want destructive=%v, got %+v", name, destructive, tool)
		}
	}
	if listed["desk__humans_only"] != nil || listed["desk__leads_only"] != nil {
		t.Fatalf("opted-out or group-gated action listed")
	}

	allowed(own, "desk__add_note", map[string]any{"title": "first", "kind": nil})
	first := noteID(own, "first")
	// merge_data: only the key is required, and an omitted column with an
	// argument default keeps its value.
	allowed(own, "desk__edit_note", map[string]any{"id": first, "status": "done"})
	allowed(own, "desk__edit_note", map[string]any{"id": first, "kind": "task"})
	if out := allowed(own, "desk__notes", nil); !strings.Contains(out, `"done"`) {
		t.Fatalf("merge_data overwrote an omitted column: %s", out)
	}
	allowed(own, "desk__ping", map[string]any{"reason": "check"})
	if hooks.Load() != 1 {
		t.Fatalf("webhook calls: %d", hooks.Load())
	}
	allowed(own, "desk__add_pair", map[string]any{"title": "paired"})
	noteID(own, "paired")

	var upload struct{ ID string }
	must(t, json.Unmarshal([]byte(allowed(own, "upload_file", map[string]any{
		"app": "desk", "action": "attach", "field": "doc", "filename": "a.txt",
		// Over the MCP SDK's 4 MiB default request limit.
		"content_base64": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("hello\n"), 1<<20)),
	})), &upload))
	refused(generic, "run_action", map[string]any{"app": "desk", "id": "attach", "args": map[string]any{"title": "no", "doc": nil}}, "required")
	allowed(own, "desk__attach", map[string]any{"title": "with file", "doc": upload.ID})

	// Row level security: another member cannot change or delete the owner's row.
	oth := connect(other)
	refused(oth, "desk__edit_note", map[string]any{"id": first, "title": "stolen"}, "row-level security")
	refused(oth, "desk__drop_note", map[string]any{"id": first}, "row-level security")
	noteID(own, "first")
	allowed(own, "desk__drop_note", map[string]any{"id": first})

	// RBAC: a viewer has no write tools, and the generic tools refuse too.
	view := connectTo("", viewer)
	if tools(view)["desk__add_note"] != nil {
		t.Fatal("viewer lists a write tool")
	}
	add := map[string]any{"app": "desk", "id": "add_note", "args": map[string]any{"title": "no"}}
	refused(view, "run_action", add, "not exposed")
	file := map[string]any{"app": "desk", "action": "attach", "field": "doc", "filename": "a.txt", "content_base64": "aGk="}
	refused(view, "upload_file", file, "permission")

	// Token scope, group requirement and agent: false.
	readOnly := connectTo("", owner, "apps:read", "apps:execute", "agent:read")
	refused(readOnly, "run_action", add, "not exposed")
	refused(readOnly, "upload_file", file, "not exposed")
	for _, id := range []string{"leads_only", "humans_only"} {
		refused(generic, "run_action", map[string]any{"app": "desk", "id": id, "args": map[string]any{"title": "no"}}, "not exposed")
	}
	if out := allowed(own, "desk__notes", nil); strings.Contains(out, `"no"`) || strings.Contains(out, "stolen") {
		t.Fatalf("a refused call wrote data: %s", out)
	}
}
