//go:build ignore

// Local end-to-end: publish Roadmap v1.1.0, seed backup-shaped data via MCP run_action,
// upgrade to examples/roadmap v2.2.1 via /mcp publish_app (dry_run then force), verify via MCP.
//
//	MEADOW_URL=http://localhost:8080 MEADOW_WORKSPACE=acme-sales \
//	go run ./scripts/roadmap_upgrade_local_mcp.go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/meadow-platform/meadow/internal/bundler"
	"github.com/meadow-platform/meadow/internal/roadmapseed"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	appSlug     = "roadmap-mcp-upg"
	adminEmail  = "admin@acme.test"
	memberEmail = "sam@acme.test"
	defaultPass = "meadow-dev"
)

type bearer struct{ tok string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.tok != "" {
		r.Header.Set("Authorization", "Bearer "+b.tok)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func main() {
	ctx := context.Background()
	base := env("MEADOW_URL", "http://localhost:8080")
	ws := env("MEADOW_WORKSPACE", "acme-sales")
	pass := env("MEADOW_SEED_PASSWORD", defaultPass)

	adminTok := cliToken(base, adminEmail, pass, ws)
	memberTok := cliToken(base, memberEmail, pass, ws)

	_ = apiJSON(base, adminTok, "DELETE", "/api/v1/workspaces/"+ws+"/apps/"+appSlug, nil)

	ensurePlatformAdmins(base, adminTok, ws, memberEmail)

	admin := connect(ctx, base, adminTok)
	defer admin.Close()
	member := connect(ctx, base, memberTok)
	defer member.Close()

	v110 := bumpRateLimits(strings.Replace(readFile("internal/manifest/testdata/roadmap-v1.1.0.yaml"), "slug: roadmap", "slug: "+appSlug, 1))
	stub := map[string]string{"src/main.tsx": "export default function App(){return null}\n"}
	callTool(admin, "publish_app", map[string]any{
		"workspace": ws, "manifest": v110, "files": stub,
	})
	fmt.Println("published v1.1.0", appSlug)

	cardIDs := importBackup(member, ws, memberTok)
	fmt.Printf("imported %d cards, 14 activity rows, settings\n", len(cardIDs))

	roadmapDir := filepath.Join("examples", "roadmap")
	roadmapBase := strings.Replace(readFile(filepath.Join(roadmapDir, "meadow.yaml")), "slug: roadmap", "slug: "+appSlug, 1)
	man221 := strings.Replace(roadmapBase, "version: 2.2.2", "version: 2.2.1", 1)
	files, err := appSourceFiles(roadmapDir)
	if err != nil {
		panic(err)
	}

	callTool(admin, "publish_app", map[string]any{
		"workspace": ws, "manifest": man221, "files": files, "dry_run": true,
	})
	fmt.Println("dry_run 2.2.1 ok")

	callTool(admin, "publish_app", map[string]any{
		"workspace": ws, "manifest": man221, "files": files, "force": true,
	})
	fmt.Println("published v2.2.1")

	planText := callTool(admin, "publish_app", map[string]any{
		"workspace": ws, "manifest": roadmapBase, "files": files, "dry_run": true,
	})
	assertNoCreateOrRename(planText)
	fmt.Println("dry_run 2.2.2 ok")

	callTool(admin, "publish_app", map[string]any{
		"workspace": ws, "manifest": roadmapBase, "files": files,
	})
	fmt.Println("published v2.2.2")

	verify(member, ws, cardIDs)
	fmt.Println("local MCP upgrade flow: OK")
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func cliToken(base, email, pass, ws string) string {
	var out struct {
		Token string `json:"token"`
	}
	status := apiJSONInto(base, "", "POST", "/api/v1/auth/cli", map[string]any{
		"email": email, "password": pass, "workspace": ws, "name": "roadmap-upgrade-local",
	}, &out)
	if status != 200 || out.Token == "" {
		panic(fmt.Sprintf("cli auth %s: HTTP %d", email, status))
	}
	return out.Token
}

func apiJSON(base, tok, method, path string, body any) int {
	return apiJSONInto(base, tok, method, path, body, nil)
}

func apiJSONInto(base, tok, method, path string, body any, out any) int {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, base+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func ensurePlatformAdmins(base, adminTok, ws, memberEmail string) {
	var users []map[string]any
	if apiJSONInto(base, adminTok, "GET", "/api/v1/workspaces/"+ws+"/users", nil, &users) != 200 {
		panic("list users failed")
	}
	var memberID string
	for _, u := range users {
		if u["email"] == memberEmail {
			memberID, _ = u["id"].(string)
			break
		}
	}
	if memberID == "" {
		panic("member not found: " + memberEmail)
	}
	st := apiJSON(base, adminTok, "POST", "/api/v1/workspaces/"+ws+"/groups", map[string]any{
		"name": "platform-admins", "description": "upgrade test", "members": []string{memberID},
	})
	if st == 201 {
		return
	}
	var groups []map[string]any
	if apiJSONInto(base, adminTok, "GET", "/api/v1/workspaces/"+ws+"/groups", nil, &groups) != 200 {
		panic("list groups failed")
	}
	var gid string
	for _, g := range groups {
		if g["slug"] == "platform-admins" || g["name"] == "platform-admins" {
			gid, _ = g["id"].(string)
			break
		}
	}
	if gid == "" {
		panic(fmt.Sprintf("platform-admins group missing after create HTTP %d", st))
	}
	if apiJSON(base, adminTok, "PUT", "/api/v1/workspaces/"+ws+"/groups/"+gid+"/members", map[string]any{"members": []string{memberID}}) != 200 {
		panic("add member to platform-admins failed")
	}
}

func connect(ctx context.Context, base, tok string) *mcp.ClientSession {
	tr := &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearer{tok}}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "roadmap-upgrade-local", Version: "1"}, nil).Connect(ctx, tr, nil)
	if err != nil {
		panic(err)
	}
	return cs
}

func importBackup(member *mcp.ClientSession, ws, memberTok string) []string {
	cards := roadmapseed.V110Cards()
	pos := map[string]float64{}
	ids := make([]string, 0, len(cards))
	for _, c := range cards {
		pos[c.Status] += 1000
		args := map[string]any{
			"title": c.Title, "area": c.Area, "status": c.Status, "position": pos[c.Status],
			"priority": c.Prio, "plan": c.Plan, "plan_section": c.Section,
		}
		if c.Code != "" {
			args["code"] = c.Code
		}
		if c.Desc != "" {
			args["description"] = c.Desc
		}
		if c.Days > 0 {
			args["estimate_days"] = c.Days
		}
		res := callTool(member, "run_action", map[string]any{
			"workspace": ws, "app": appSlug, "id": "create_card", "args": args,
		})
		ids = append(ids, rowID(res))
	}
	moves := [][2]string{
		{"backlog", "next"}, {"next", "in_progress"}, {"in_progress", "review"}, {"review", "done"},
		{"done", "next"}, {"next", "backlog"}, {"backlog", "next"}, {"next", "in_progress"},
		{"in_progress", "next"}, {"next", "review"}, {"review", "in_progress"}, {"in_progress", "done"},
		{"done", "backlog"}, {"backlog", "in_progress"},
	}
	for i, mv := range moves {
		callTool(member, "run_action", map[string]any{
			"workspace": ws, "app": appSlug, "id": "log_move",
			"args": map[string]any{"card_id": ids[i%len(ids)], "from_status": mv[0], "to_status": mv[1]},
		})
	}
	callTool(member, "run_action", map[string]any{
		"workspace": ws, "app": appSlug, "id": "set_setting",
		"args": map[string]any{"name": "default_plan", "value": "roadmap"},
	})
	_ = memberTok
	return ids
}

func verify(member *mcp.ClientSession, ws string, cardIDs []string) {
	boards := queryRows(member, ws, "list_boards", nil)
	if len(boards) != 1 {
		panic(fmt.Sprintf("list_boards: want 1, got %d", len(boards)))
	}
	boardID, _ := boards[0]["id"].(string)
	issues := queryRows(member, ws, "list_issues", map[string]any{"board_id": boardID})
	if len(issues) != 71 {
		panic(fmt.Sprintf("list_issues: want 71, got %d", len(issues)))
	}
	sort.Slice(issues, func(i, j int) bool {
		return num(issues[i]["key_num"]) < num(issues[j]["key_num"])
	})
	validSt := map[string]bool{"backlog": true, "todo": true, "in_progress": true, "in_review": true, "done": true, "canceled": true, "duplicate": true}
	validPr := map[string]bool{"urgent": true, "high": true, "medium": true, "low": true, "none": true}
	estN := 0
	for i, row := range issues {
		wantKey := fmt.Sprintf("MDW-%d", i+1)
		key, _ := row["issue_key"].(string)
		if key != wantKey {
			panic(fmt.Sprintf("key_num order %d: issue_key=%s want %s", i+1, key, wantKey))
		}
		st, _ := row["status"].(string)
		pr, _ := row["priority"].(string)
		if !validSt[st] || !validPr[pr] {
			panic(fmt.Sprintf("invalid enum on %s", key))
		}
		if row["estimate"] != nil {
			estN++
		}
	}
	if estN < 30 {
		panic(fmt.Sprintf("expected many migrated estimates, got %d", estN))
	}
	act := 0
	for _, id := range cardIDs {
		act += len(queryRows(member, ws, "issue_activity", map[string]any{"issue_id": id}))
	}
	if act != 14 {
		panic(fmt.Sprintf("issue_activity: want 14, got %d", act))
	}
	settings := queryRows(member, ws, "get_settings", nil)
	if len(settings) < 1 {
		panic("get_settings: empty")
	}
	callTool(member, "run_action", map[string]any{
		"workspace": ws, "app": appSlug, "id": "create_issue",
		"args": map[string]any{
			"board_id": boardID, "title": "MCP verify next key", "area": "product",
		},
	})
	after := queryRows(member, ws, "list_issues", map[string]any{"board_id": boardID})
	if len(after) != 72 {
		panic(fmt.Sprintf("after create_issue: want 72 issues, got %d", len(after)))
	}
	var saw72 bool
	for _, row := range after {
		if row["issue_key"] == "MDW-72" {
			saw72 = true
		}
	}
	if !saw72 {
		panic("create_issue did not produce MDW-72")
	}
}

func num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		i, _ := x.Int64()
		return int(i)
	default:
		return 0
	}
}

func rowID(toolJSON string) string {
	return firstRow(toolJSON)["id"].(string)
}

func firstRow(toolJSON string) map[string]any {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(toolJSON), &parsed); err != nil {
		panic(err)
	}
	rows, _ := parsed["rows"].([]any)
	if len(rows) == 0 {
		panic("no rows in action result")
	}
	row, _ := rows[0].(map[string]any)
	return row
}

func queryRows(cs *mcp.ClientSession, ws, id string, args map[string]any) []map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	text := callTool(cs, "run_query", map[string]any{"workspace": ws, "app": appSlug, "id": id, "args": args})
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		panic(err)
	}
	raw, _ := parsed["rows"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func callTool(cs *mcp.ClientSession, name string, args map[string]any) string {
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
	if r.IsError {
		failTool(name, r)
	}
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	panic(name + ": empty tool result")
}

func failTool(name string, r *mcp.CallToolResult) {
	var b strings.Builder
	b.WriteString(name + " failed:\n")
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	panic(b.String())
}

func assertNoCreateOrRename(planJSON string) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(planJSON), &parsed); err != nil {
		panic(err)
	}
	summary, _ := parsed["summary"].([]any)
	for _, line := range summary {
		s, _ := line.(string)
		if strings.HasPrefix(s, "create_table ") || strings.HasPrefix(s, "rename_table ") ||
			strings.HasPrefix(s, "DESTRUCTIVE create_table ") || strings.HasPrefix(s, "DESTRUCTIVE rename_table ") {
			panic("2.2.2 republish plan must not create or rename tables: " + s)
		}
	}
}

func bumpRateLimits(s string) string {
	for _, old := range []string{"rate_limit: 30/min", "rate_limit: 60/min", "rate_limit: 120/min", "rate_limit: 20/min", "rate_limit: 10/min"} {
		s = strings.ReplaceAll(s, old, "rate_limit: 10000/min")
	}
	return s
}

func appSourceFiles(dir string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.Walk(filepath.Join(dir, "src"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := bundler.BuildFiles(files, true); err != nil {
		return nil, fmt.Errorf("bundle preflight: %w", err)
	}
	return files, nil
}
