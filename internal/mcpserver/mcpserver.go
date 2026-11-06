// Package mcpserver exposes Meadow to coding agents over MCP: on stdio
// (`meadow mcp`, using the CLI login and local app directories) and over
// Streamable HTTP at /mcp inside meadow-server (NewRemote: the caller's own
// token, no access to the server's filesystem).
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/meadow-platform/meadow/internal/bundler"
	"github.com/meadow-platform/meadow/internal/client"
	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/scaffold"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const instructions = `Meadow hosts internal apps: a meadow.yaml manifest (tables with RLS, typed parameterized queries, actions, exports/imports) plus a React + antd bundle in src/main.tsx that talks to the backend only through @meadow/sdk (useQuery, useAction, toast). Typical loop: scaffold_app → edit files → validate_manifest → publish_app (dry_run first when changing existing tables) → run_query to check data. Read get_manifest_schema before writing a manifest.

When sharing an app link with a user, give them the app's url field (or public_url for anonymous public apps). Never share content_url — that is the internal iframe content origin, not a browser link.`

type empty struct{}

type wsArg struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"workspace slug; defaults to the CLI's current workspace"`
}

type scaffoldIn struct {
	Slug string `json:"slug" jsonschema:"app slug, lowercase with dashes, e.g. vendor-reviews"`
	Name string `json:"name,omitempty" jsonschema:"display name"`
	Dir  string `json:"dir,omitempty" jsonschema:"directory to write into; omit to only return the file contents"`
}

type validateIn struct {
	Manifest string `json:"manifest,omitempty" jsonschema:"meadow.yaml contents"`
	Dir      string `json:"dir,omitempty" jsonschema:"app directory containing meadow.yaml (used when manifest is empty)"`
}

type publishIn struct {
	Dir       string            `json:"dir,omitempty" jsonschema:"app directory containing meadow.yaml and src/main.tsx (stdio only)"`
	Manifest  string            `json:"manifest,omitempty" jsonschema:"meadow.yaml contents"`
	Files     map[string]string `json:"files,omitempty" jsonschema:"app sources by path, e.g. {\"src/main.tsx\": \"...\"} (with manifest)"`
	Workspace string            `json:"workspace,omitempty" jsonschema:"workspace slug"`
	Force     bool              `json:"force,omitempty" jsonschema:"allow destructive schema changes (drops data)"`
	DryRun    bool              `json:"dry_run,omitempty" jsonschema:"validate and plan the migration without applying it"`
}

type appIn struct {
	Slug      string `json:"slug" jsonschema:"app slug"`
	Workspace string `json:"workspace,omitempty" jsonschema:"workspace slug"`
}

type searchIn struct {
	Query     string `json:"query" jsonschema:"text to match against slug, name, folder path and description"`
	Workspace string `json:"workspace,omitempty" jsonschema:"workspace slug; defaults to the CLI's current workspace"`
}

type callIn struct {
	App       string         `json:"app" jsonschema:"app slug"`
	ID        string         `json:"id" jsonschema:"query or action id from the manifest"`
	Args      map[string]any `json:"args,omitempty" jsonschema:"named arguments"`
	Workspace string         `json:"workspace,omitempty" jsonschema:"workspace slug"`
}

// New builds the stdio MCP server. Config is re-read on every call so `meadow login` takes effect immediately.
func New(version string) *mcp.Server {
	return build(version, false, func(w string) (*client.Client, string, error) {
		cfg := client.LoadConfig()
		if cfg.Token == "" {
			return nil, "", errors.New("not logged in: run `meadow login` in a terminal first")
		}
		if w == "" {
			w = cfg.Workspace
		}
		return client.New(cfg), w, nil
	}, nil)
}

// ToolHook runs before each tool (return error to abort) and after (err is the tool result).
type ToolHook struct {
	Before func(ctx context.Context, tool string) error
	After  func(ctx context.Context, tool string, err error)
}

// NewRemote builds the MCP server for one HTTP request: every tool calls the
// Meadow API through c (authenticated as the caller, so RBAC and RLS apply
// exactly as for the API), and no tool reads or writes the server's files.
func NewRemote(version string, c *client.Client, hook *ToolHook) *mcp.Server {
	return build(version, true, func(w string) (*client.Client, string, error) { return c, w, nil }, hook)
}

var errNoFS = errors.New("dir is not available over HTTP: pass the file contents instead")

func build(version string, remote bool, conn func(w string) (*client.Client, string, error), hook *ToolHook) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "meadow", Version: version}, &mcp.ServerOptions{Instructions: instructions})
	needWS := func(w string) error {
		if w == "" {
			if remote {
				return errors.New("no workspace: pass workspace (see list_workspaces)")
			}
			return errors.New("no workspace: pass workspace or run `meadow use <workspace>`")
		}
		return nil
	}

	mcp.AddTool(s, &mcp.Tool{Name: "get_manifest_schema", Description: "JSON Schema of meadow.yaml plus authoring rules. Read this before writing or changing a manifest."},
		withHook(hook, "get_manifest_schema", func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			return text(rules + "\n\nJSON Schema:\n" + string(manifest.JSONSchema)), nil, nil
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "scaffold_app", Description: pick(remote, "Create a starter app (meadow.yaml, src/main.tsx, editor types). Writes to dir when given, otherwise returns the files.",
		"Create a starter app (meadow.yaml, src/main.tsx, editor types) and return the files."), InputSchema: inputSchema[scaffoldIn](remote)},
		withHook(hook, "scaffold_app", func(ctx context.Context, _ *mcp.CallToolRequest, in scaffoldIn) (*mcp.CallToolResult, any, error) {
			if in.Dir != "" && remote {
				return nil, nil, errNoFS
			}
			if in.Dir != "" {
				paths, err := scaffold.Write(in.Dir, in.Slug, in.Name)
				if err != nil {
					return nil, nil, err
				}
				return jsonResult(map[string]any{"created": paths})
			}
			files, err := scaffold.Files(in.Slug, in.Name)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(files)
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "validate_manifest", Description: "Validate a meadow.yaml locally (schema, types, SQL, RLS expressions, exports). Returns errors and warnings.", InputSchema: inputSchema[validateIn](remote)},
		withHook(hook, "validate_manifest", func(ctx context.Context, _ *mcp.CallToolRequest, in validateIn) (*mcp.CallToolResult, any, error) {
			src := []byte(in.Manifest)
			if len(src) == 0 {
				if in.Dir == "" {
					return nil, nil, errors.New("pass manifest or dir")
				}
				if remote {
					return nil, nil, errNoFS
				}
				b, err := os.ReadFile(filepath.Join(in.Dir, "meadow.yaml"))
				if err != nil {
					return nil, nil, err
				}
				src = b
			}
			return jsonResult(Validate(src))
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "publish_app", Description: pick(remote, "Build and publish an app: either dir or manifest plus files (src/main.tsx and its relative imports). Applies additive schema migrations; destructive changes need force. Use dry_run to preview the plan. The result app object includes url to share with users (not content_url).",
		"Build and publish an app from manifest plus files (src/main.tsx and its relative imports; bundled on the server). Applies additive schema migrations; destructive changes need force. Use dry_run to preview the plan. The result app object includes url to share with users (not content_url)."), InputSchema: inputSchema[publishIn](remote)},
		withHook(hook, "publish_app", func(ctx context.Context, _ *mcp.CallToolRequest, in publishIn) (*mcp.CallToolResult, any, error) {
			c, w, err := conn(in.Workspace)
			if err != nil {
				return nil, nil, err
			}
			if err := needWS(w); err != nil {
				return nil, nil, err
			}
			opts := client.PublishOptions{Force: in.Force, DryRun: in.DryRun, Trigger: "mcp"}
			var res map[string]any
			switch {
			case in.Manifest != "":
				var bundle []byte
				if len(in.Files) > 0 {
					if bundle, err = bundler.BuildFiles(in.Files, true); err != nil {
						return nil, nil, err
					}
				}
				res, err = c.PublishBytes(w, []byte(in.Manifest), bundle, opts)
			case in.Dir == "":
				return nil, nil, errors.New("pass manifest and files, or dir")
			case remote:
				return nil, nil, errNoFS
			default:
				res, err = c.Publish(w, in.Dir, opts)
			}
			if err != nil {
				if res != nil {
					b, _ := json.MarshalIndent(res, "", "  ")
					return nil, nil, fmt.Errorf("%v\n%s", err, b)
				}
				return nil, nil, err
			}
			return jsonResult(res)
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "list_workspaces", Description: "Workspaces the signed-in user belongs to, with their permissions."},
		withHook(hook, "list_workspaces", func(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
			c, _, err := conn("")
			if err != nil {
				return nil, nil, err
			}
			out, err := c.Workspaces()
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(out)
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "list_apps", Description: "Compact apps and datasets for a workspace plus apps shared with you: slug, name, id, workspace, folder_path, shared_from, version, updated_at and url. Use get_app for full manifest detail.", InputSchema: inputSchema[wsArg](remote)},
		withHook(hook, "list_apps", func(ctx context.Context, _ *mcp.CallToolRequest, in wsArg) (*mcp.CallToolResult, any, error) {
			c, w, err := conn(in.Workspace)
			if err != nil {
				return nil, nil, err
			}
			if err := needWS(w); err != nil {
				return nil, nil, err
			}
			out, err := compactApps(c, w, "")
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(out)
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "search_apps", Description: "Search the compact app catalog server-side by slug, name, folder path or description. Includes apps shared with you.", InputSchema: inputSchema[searchIn](remote)},
		withHook(hook, "search_apps", func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			c, w, err := conn(in.Workspace)
			if err != nil {
				return nil, nil, err
			}
			if err := needWS(w); err != nil {
				return nil, nil, err
			}
			out, err := compactApps(c, w, in.Query)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(out)
		}))

	mcp.AddTool(s, &mcp.Tool{Name: "get_app", Description: "An app's live manifest, tables, endpoints, data sharing grants and versions. Includes url (shell link); public_url when anonymously public. Never share content_url with end users."},
		withHook(hook, "get_app", func(ctx context.Context, _ *mcp.CallToolRequest, in appIn) (*mcp.CallToolResult, any, error) {
			c, w, err := conn(in.Workspace)
			if err != nil {
				return nil, nil, err
			}
			if err := needWS(w); err != nil {
				return nil, nil, err
			}
			out, err := c.App(w, in.Slug)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(out)
		}))

	call := func(kind, tool string) func(context.Context, *mcp.CallToolRequest, callIn) (*mcp.CallToolResult, any, error) {
		return withHook(hook, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in callIn) (*mcp.CallToolResult, any, error) {
			c, w, err := conn(in.Workspace)
			if err != nil {
				return nil, nil, err
			}
			if err := needWS(w); err != nil {
				return nil, nil, err
			}
			out, err := c.Call(w, in.App, kind, in.ID, in.Args)
			if err != nil {
				return nil, nil, err
			}
			return jsonResult(out)
		})
	}
	mcp.AddTool(s, &mcp.Tool{Name: "run_query", Description: "Run a declared query as the signed-in user (RLS applies). Returns columns and rows."}, call("queries", "run_query"))
	mcp.AddTool(s, &mcp.Tool{Name: "run_action", Description: "Run a declared action as the signed-in user (insert_data, merge_data, delete_data, call_webhook, transaction)."}, call("actions", "run_action"))
	return s
}

func withHook[H any](hook *ToolHook, name string, fn func(context.Context, *mcp.CallToolRequest, H) (*mcp.CallToolResult, any, error)) func(context.Context, *mcp.CallToolRequest, H) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in H) (*mcp.CallToolResult, any, error) {
		if hook != nil && hook.Before != nil {
			if err := hook.Before(ctx, name); err != nil {
				return nil, nil, err
			}
		}
		res, out, err := fn(ctx, req, in)
		if hook != nil && hook.After != nil {
			hook.After(ctx, name, err)
		}
		return res, out, err
	}
}

// Validate parses and validates a manifest, returning a JSON-friendly report.
func Validate(src []byte) map[string]any {
	m, err := manifest.Parse(src)
	if err != nil {
		return map[string]any{"ok": false, "errors": []manifest.Issue{{Message: err.Error()}}, "warnings": []manifest.Issue{}}
	}
	vr := manifest.Validate(m)
	errs, warns := vr.Errors, vr.Warnings
	if errs == nil {
		errs = []manifest.Issue{}
	}
	if warns == nil {
		warns = []manifest.Issue{}
	}
	return map[string]any{"ok": vr.OK(), "errors": errs, "warnings": warns, "slug": m.Slug, "version": m.Version}
}

func pick(remote bool, stdio, http string) string {
	if remote {
		return http
	}
	return stdio
}

// inputSchema is In's inferred schema. Over HTTP the server has no filesystem
// and no CLI config, so dir is dropped and workspace is described as required.
func inputSchema[In any](remote bool) *jsonschema.Schema {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	if remote {
		delete(s.Properties, "dir")
		if w := s.Properties["workspace"]; w != nil {
			w.Description = "workspace slug (see list_workspaces)"
		}
	}
	return s
}

func text(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func jsonResult(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return text(string(b)), nil, nil
}

// compactApps merges a workspace catalog with apps shared with the caller.
// A shared-only recipient has no catalog (the API answers 404), but still sees
// their shares with shared_from and the effective operate level.
func compactApps(c *client.Client, workspace, query string) ([]map[string]any, error) {
	apps, appsErr := c.AppsSearch(workspace, query)
	if appsErr != nil {
		var ae *client.APIError
		if !errors.As(appsErr, &ae) || ae.Status != 404 {
			return nil, appsErr
		}
		apps = nil
	}
	shared, err := c.Shared(query)
	if err != nil {
		return nil, err
	}
	// The workspace argument scopes the result: a share-only recipient may list
	// the workspace their shared app lives in, but a foreign workspace with no
	// catalog and no shares stays an error instead of silently returning [].
	if workspace != "" {
		inWS := shared[:0]
		for _, s := range shared {
			if ws, _ := s["workspace"].(string); ws == workspace {
				inWS = append(inWS, s)
			}
		}
		shared = inWS
	}
	if appsErr != nil && len(shared) == 0 {
		return nil, appsErr
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	add := func(m map[string]any, sharedFrom string, level string) {
		id, _ := m["id"].(string)
		if id == "" {
			id, _ = m["app_id"].(string)
		}
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ws, _ := m["workspace"].(string)
		row := map[string]any{
			"id":          id,
			"slug":        m["slug"],
			"name":        m["name"],
			"workspace":   ws,
			"folder_path": m["folder_path"],
			"shared_from": sharedFrom,
			"version":     m["version"],
			"updated_at":  m["published_at"],
			"kind":        m["kind"],
			"url":         m["url"],
		}
		if level != "" {
			row["level"] = level
		}
		out = append(out, row)
	}
	for _, a := range apps {
		add(a, "", "")
	}
	for _, s := range shared {
		level, _ := s["level"].(string)
		from, _ := s["workspace"].(string)
		add(s, from, level)
	}
	return out, nil
}

const rules = `Authoring rules:
- Tables get id (uuid), created_at, created_by, updated_at automatically. Column types: text, int, bigint, number, numeric(p,s), boolean, date, timestamp, uuid, json, enum (values: [...]), user, ref (to another table in the app).
- Every table needs rls: select/insert/update/delete SQL predicates. Helpers: current_user_id(), current_user_email(), has_group('slug').
- Queries are SQL with :named args; declare every arg with a type (or ref: table.column). Optional args are NULL when omitted. :user_id and :user_email are injected from the session.
- Actions: insert_data / merge_data / delete_data on one table (args map to columns), or call_webhook (URL must be on the webhook allowlist; {{args.name}} is URL-escaped per path segment; the result includes status, content_type and body). Imported actions are called as "<app>.<action>".
- Tables are private by default (a table may set visibility: public|protected to export itself read-only). Share stable read contracts with exports: [{name: deals_v1, sql: ..., columns: {...}, visibility: private|protected|public, share_with: [app:x, workspace:y]}] or {name: create_deal, kind: action}. Import with imports: [crm.deals_v1]. Protected imports need an approval grant; importers get SELECT only, and writes go through exported actions.
- Snowflake: declare connections: [{name: warehouse, kind: snowflake}] (instance admins register globals under Settings → Instance connections; each workspace opts in under Settings → Connections with an alias). Queries set connection: warehouse and may set role, warehouse, database, schema, and require: group-slug (caller must be in that workspace group). One read-only SELECT/WITH with :named args; actions cannot target a connection. If the user has not linked OAuth, the runtime returns snowflake_auth_required (401) with connection_id so the shell can open the OAuth start URL.
- Secrets: optional top-level secrets: [{name: api_key}] lists vault secret names the app may use in {{secret:name}} placeholders (webhooks, email). Declare the value under Settings → Secrets (workspace or instance); never put secrets in the manifest.
- Email: optional email_templates: [{id, subject, text, html}] and after_commit: [{email: {to, subject, text|html|template, attachments: [{file: arg_name}]}}] on transaction actions. Mail is queued after commit (at-least-once). From address must be allowed for the workspace; anonymous/external actions cannot use {{args.*}} for recipients.
- Removing or retyping columns is destructive and requires force.
- In YAML flow maps quote values that look like numbers or contain ':' (e.g. toolchain: "2026.10").
- Frontend: export default a React component from src/main.tsx. Only react, react-dom, antd, @ant-design/icons, dayjs and @meadow/sdk are available; no network access other than the SDK.`
