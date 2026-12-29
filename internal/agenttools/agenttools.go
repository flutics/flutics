// Package agenttools turns an app's manifest queries and actions into typed
// MCP tools for one user. The same registry feeds the REST endpoints
// (GET /agent/tools, POST /agent/call), `flutics mcp` and the remote /mcp
// server, so the tool list, schemas, annotations and filters are identical
// everywhere.
//
// Tools are computed from live manifests; nothing is generated or deployed per
// app. Filtering is the intersection of the user's permissions, the token's
// scopes, the manifest agent flags and the workspace admin switches. The
// registry never reads data and never returns SQL or RLS expressions.
package agenttools

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/google/jsonschema-go/jsonschema"
)

// Kinds of tools.
const (
	Query  = "query"
	Action = "action"
)

// Annotations mirrors the MCP ToolAnnotations hints.
type Annotations struct {
	ReadOnlyHint    bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// Tool is one generated agent tool.
type Tool struct {
	Name          string             `json:"name"`
	Title         string             `json:"title"`
	FullName      string             `json:"full_name"`
	Description   string             `json:"description"`
	App           string             `json:"app"`
	AppName       string             `json:"app_name"`
	Kind          string             `json:"kind"` // query | action
	ActionKind    string             `json:"action_kind,omitempty"`
	ID            string             `json:"id"`
	InputSchema   *jsonschema.Schema `json:"input_schema"`
	OutputSchema  *jsonschema.Schema `json:"output_schema,omitempty"`
	Annotations   Annotations        `json:"annotations"`
	Confirm       bool               `json:"confirm,omitempty"`
	RequiresGroup string             `json:"requires_group,omitempty"`
}

// App is one app's manifest plus catalog metadata.
type App struct {
	Slug        string
	Name        string
	Description string
	Owner       string
	Manifest    *manifest.Manifest
}

// Settings are the workspace admin switches for agent access.
type Settings struct {
	Enabled            bool            `json:"enabled"`
	Writes             bool            `json:"writes"`
	ConfirmDestructive bool            `json:"confirm_destructive"`
	Apps               map[string]bool `json:"apps,omitempty"` // slug -> allowed; false hides the app
	BudgetPerHour      int             `json:"budget_per_hour,omitempty"`
}

// DefaultSettings returns the defaults for a workspace with no stored setting.
func DefaultSettings() Settings {
	return Settings{Enabled: true, Writes: true, Apps: map[string]bool{}, BudgetPerHour: DefaultBudgetPerHour}
}

// DefaultBudgetPerHour is the per-token agent budget when nothing is stored.
const DefaultBudgetPerHour = 600

// BuildInput is the effective identity and configuration for one tool list.
type BuildInput struct {
	Perms    rbac.Set
	Scopes   []string // token scopes; empty means a browser session
	Groups   []string // workspace groups (for manifest require:)
	Settings Settings
	Apps     []App
	Pinned   map[string]bool // pinned app slugs (shell sidebar)
	Mode     string          // "apps" | "generic" | "both"; empty = default
	Shared   bool            // share-only principal in the home workspace
}

// Build returns the tools this caller may use, in a stable order: app slug,
// then manifest order (queries before actions).
func Build(in BuildInput) []*Tool {
	if !in.Settings.Enabled {
		return nil
	}
	if !scopeAllows(in.Scopes, "agent:read") {
		return nil
	}
	canRead := in.Perms.Has(rbac.AppsRead)
	canWrite := in.Perms.Has(rbac.AppsExecute) && in.Settings.Writes && scopeAllows(in.Scopes, "agent:write")
	if in.Shared {
		canRead = scopeAllows(in.Scopes, "agent:read")
		canWrite = canRead && in.Settings.Writes && scopeAllows(in.Scopes, "agent:write")
	}
	allowedApps := scopeApps(in.Scopes)
	groups := lowerSet(in.Groups)

	apps := append([]App(nil), in.Apps...)
	sort.SliceStable(apps, func(i, j int) bool { return apps[i].Slug < apps[j].Slug })
	bySlug := map[string]*App{}
	for i := range apps {
		bySlug[apps[i].Slug] = &apps[i]
	}
	out := []*Tool{}
	for _, app := range apps {
		m := app.Manifest
		if m == nil || m.AgentMode() == manifest.AgentNone {
			continue
		}
		if v, ok := in.Settings.Apps[app.Slug]; ok && !v {
			continue
		}
		if allowedApps != nil && !allowedApps[app.Slug] {
			continue
		}
		appName := app.Name
		if appName == "" {
			appName = app.Slug
		}
		for _, q := range m.Queries {
			if !canRead || !m.QueryExposed(q) {
				continue
			}
			if q.Require != "" && !groups[strings.ToLower(q.Require)] {
				continue
			}
			out = append(out, queryTool(app, appName, q))
		}
		if !canWrite {
			continue
		}
		names := newNames(app.Slug, m)
		for _, a := range m.Actions {
			if in.Shared && !a.AllowShared {
				continue
			}
			if !m.ActionExposed(a) {
				continue
			}
			if a.Require != "" && !groups[strings.ToLower(a.Require)] {
				continue
			}
			t := actionTool(app, appName, a, in.Settings.ConfirmDestructive)
			if names.queries[t.Name] {
				t.Name = names.free(a.ID)
			}
			out = append(out, t)
		}
		// Imported actions are tools of the importing app (`<app-slug>__<id>`
		// with the dotted import ref as id) so they pass through exactly the
		// same scope, admin-switch, manifest and confirmation checks as local
		// actions. Both apps must allow it: the importer must expose actions
		// (not agent: read) and the exporter must expose the action (its own
		// agent mode, per-action flag, admin switch and token app scope).
		if in.Shared || m.AgentMode() != manifest.AgentAll {
			continue
		}
		for _, ref := range m.Imports {
			ex, a := resolveImportedAction(bySlug, ref)
			if a == nil {
				continue
			}
			if ex.Manifest.AgentMode() == manifest.AgentNone || !ex.Manifest.ActionExposed(a) {
				continue
			}
			if v, ok := in.Settings.Apps[ex.Slug]; ok && !v {
				continue
			}
			if allowedApps != nil && !allowedApps[ex.Slug] {
				continue
			}
			if a.Require != "" && !groups[strings.ToLower(a.Require)] {
				continue
			}
			t := importedActionTool(app, appName, ex, a, ref, in.Settings.ConfirmDestructive)
			if names.queries[t.Name] || names.actions[t.Name] {
				t.Name = names.free(strings.ReplaceAll(ref, ".", "__"))
			}
			names.actions[t.Name] = true
			out = append(out, t)
		}
	}
	return out
}

// toolNames tracks one app's MCP tool names. Query ids, action ids and import
// refs are separate namespaces in a manifest but one namespace over MCP, where a
// duplicate name silently replaces the earlier tool. Names are reserved from the
// whole manifest, not from what this caller sees, so a name never changes
// between a read and a write for different callers.
type toolNames struct {
	app              string
	queries, actions map[string]bool
}

func newNames(app string, m *manifest.Manifest) toolNames {
	n := toolNames{app: app, queries: map[string]bool{}, actions: map[string]bool{}}
	for _, q := range m.Queries {
		n.queries[manifest.AgentToolName(app, q.ID)] = true
	}
	for _, a := range m.Actions {
		n.actions[manifest.AgentToolName(app, a.ID)] = true
	}
	return n
}

// free returns the first "_action" suffixed name that nothing else uses.
func (n toolNames) free(id string) string {
	for {
		id += "_action"
		if name := manifest.AgentToolName(n.app, id); !n.queries[name] && !n.actions[name] {
			n.actions[name] = true
			return name
		}
	}
}

// resolveImportedAction resolves an app's "<exporter>.<action>" import to the
// exporter app in the same workspace and its declared action. It returns a nil
// action when the import is not present in this tool list, is not an action
// export, or the exporter does not declare it.
func resolveImportedAction(bySlug map[string]*App, ref string) (*App, *manifest.Action) {
	ir, ok := manifest.ParseImport(ref)
	if !ok {
		return nil, nil
	}
	ex, ok := bySlug[ir.App]
	if !ok || ex.Manifest == nil {
		return nil, nil
	}
	exported := false
	for _, e := range ex.Manifest.Exports {
		if e != nil && e.Kind == "action" && e.Name == ir.Export {
			exported = true
			break
		}
	}
	if !exported {
		return nil, nil
	}
	if a := ex.Manifest.Action(ir.Export); a != nil {
		return ex, a
	}
	return nil, nil
}

// ToolMode decides which tools a connection exposes. With more than
// MaxPerAppTools per-app tools, the default is the generic tools plus the
// caller's pinned apps so clients that cap their tool count still work.
const MaxPerAppTools = 60

func ToolMode(requested string, tools []*Tool, pinned map[string]bool) string {
	switch requested {
	case "apps", "generic", "both":
		return requested
	}
	if len(tools) <= MaxPerAppTools {
		return "both"
	}
	return "generic+pinned"
}

// FilterMode applies a tool mode to a built list.
func FilterMode(mode string, tools []*Tool, pinned map[string]bool) []*Tool {
	switch mode {
	case "generic":
		return nil
	case "generic+pinned":
		out := []*Tool{}
		for _, t := range tools {
			if pinned[t.App] {
				out = append(out, t)
			}
		}
		return out
	default:
		return tools
	}
}

func queryTool(app App, appName string, q *manifest.Query) *Tool {
	full := app.Slug + "__" + q.ID
	return &Tool{
		Name:         manifest.AgentToolName(app.Slug, q.ID),
		Title:        full,
		FullName:     full,
		Description:  describe(appName, "Query", q.ID, q.Description),
		App:          app.Slug,
		AppName:      appName,
		Kind:         Query,
		ID:           q.ID,
		InputSchema:  inputSchema(q.Args),
		OutputSchema: queryOutputSchema(),
		Annotations: Annotations{
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(false),
		},
		RequiresGroup: q.Require,
	}
}

func actionTool(app App, appName string, a *manifest.Action, confirmDestructive bool) *Tool {
	return newActionTool(app.Slug, appName, a.ID, manifest.AgentToolName(app.Slug, a.ID), app.Slug+"__"+a.ID, a, confirmDestructive)
}

// importedActionTool describes an imported action as a tool of the importing
// app. The tool id stays the dotted import ref (what RunAction expects); the
// MCP tool name replaces the dot because MCP names only allow [A-Za-z0-9_-].
func importedActionTool(app App, appName string, ex *App, a *manifest.Action, ref string, confirmDestructive bool) *Tool {
	nameID := strings.ReplaceAll(ref, ".", "__")
	full := app.Slug + "__" + ref
	exName := ex.Name
	if exName == "" {
		exName = ex.Slug
	}
	return newActionTool(app.Slug, appName+" (imported from "+exName+")", ref,
		manifest.AgentToolName(app.Slug, nameID), full, a, confirmDestructive)
}

func newActionTool(appSlug, appName, id, name, fullName string, a *manifest.Action, confirmDestructive bool) *Tool {
	t := &Tool{
		Name:          name,
		Title:         fullName,
		FullName:      fullName,
		Description:   describe(appName, "Action", id, a.Description),
		App:           appSlug,
		AppName:       appName,
		Kind:          Action,
		ActionKind:    a.Kind,
		ID:            id,
		InputSchema:   actionInputSchema(a),
		OutputSchema:  actionOutputSchema(),
		Confirm:       a.AgentConfirm || (confirmDestructive && isDestructive(a.Kind)),
		RequiresGroup: a.Require,
	}
	switch a.Kind {
	case "insert_data":
		t.Annotations = Annotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}
	case "merge_data":
		t.Annotations = Annotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: a.Upsert && len(a.Key) > 0, OpenWorldHint: boolPtr(false)}
	case "delete_data":
		t.Annotations = Annotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(false)}
	case "call_webhook":
		t.Annotations = Annotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(true)}
	default: // transaction
		open := false
		for _, step := range a.AfterCommit {
			if step.Webhook != nil {
				open = true
			}
		}
		t.Annotations = Annotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(open)}
	}
	return t
}

func isDestructive(kind string) bool {
	return kind == "merge_data" || kind == "delete_data" || kind == "call_webhook" || kind == "transaction"
}

func describe(appName, kind, id, desc string) string {
	desc = manifest.SanitizeDescription(desc, manifest.MaxDescription)
	if desc == "" {
		return fmt.Sprintf("%s %s in %s", kind, id, appName)
	}
	return appName + ": " + desc
}

// Find returns the tool for an app/kind/id, or nil when it is not exposed.
func Find(tools []*Tool, app, kind, id string) *Tool {
	for _, t := range tools {
		if t.App == app && t.Kind == kind && t.ID == id {
			return t
		}
	}
	return nil
}

// AppsSummary is the per-app counts shown by list_apps and describe_app.
type AppsSummary struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Owner       string `json:"owner,omitempty"`
	Queries     int    `json:"queries"`
	Actions     int    `json:"actions"`
}

// Summary groups exposed tools by app.
func Summary(tools []*Tool, apps []App) []AppsSummary {
	bySlug := map[string]*AppsSummary{}
	out := []AppsSummary{}
	for _, t := range tools {
		s := bySlug[t.App]
		if s == nil {
			s = &AppsSummary{Slug: t.App, Name: t.AppName}
			for _, a := range apps {
				if a.Slug == t.App {
					s.Description = manifest.SanitizeDescription(a.Description, manifest.MaxDescription)
					s.Owner = a.Owner
					if a.Name != "" {
						s.Name = a.Name
					}
				}
			}
			bySlug[t.App] = s
			out = append(out, *s)
		}
	}
	// Second pass: mutate the copies in out by index.
	for i := range out {
		for _, t := range tools {
			if t.App == out[i].Slug {
				if t.Kind == Query {
					out[i].Queries++
				} else {
					out[i].Actions++
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// DescribeApp returns one app's exposed queries and actions with schemas,
// hints and descriptions. It contains no SQL and no RLS text.
func DescribeApp(tools []*Tool, apps []App, slug string) (map[string]any, bool) {
	var app *App
	for i := range apps {
		if apps[i].Slug == slug {
			app = &apps[i]
			break
		}
	}
	if app == nil {
		return nil, false
	}
	queries, actions := []*Tool{}, []*Tool{}
	for _, t := range tools {
		if t.App != slug {
			continue
		}
		if t.Kind == Query {
			queries = append(queries, t)
		} else {
			actions = append(actions, t)
		}
	}
	if len(queries)+len(actions) == 0 {
		return nil, false
	}
	return map[string]any{
		"app":         app.Slug,
		"name":        app.Name,
		"description": manifest.SanitizeDescription(app.Description, manifest.MaxDescription),
		"owner":       app.Owner,
		"queries":     queries,
		"actions":     actions,
	}, true
}

// ---- schema generation ----

func inputSchema(args []*manifest.Arg) *jsonschema.Schema {
	props := map[string]*jsonschema.Schema{}
	required := []string{}
	for _, a := range args {
		if a == nil || a.Source == "session" {
			continue
		}
		props[a.Name] = argSchema(a)
		if !a.Optional && a.Default == nil {
			required = append(required, a.Name)
		}
	}
	return &jsonschema.Schema{Type: "object", Properties: props, Required: required}
}

// actionInputSchema matches the runtime's merge_data semantics: omitted columns
// stay unchanged, so only key arguments are required and other arguments carry
// no default (MCP servers write schema defaults into the call).
func actionInputSchema(a *manifest.Action) *jsonschema.Schema {
	s := inputSchema(a.Args)
	if a.Kind == "merge_data" {
		s.Required = slices.DeleteFunc(s.Required, func(name string) bool { return !slices.Contains(a.Key, name) })
		for name, p := range s.Properties {
			if !slices.Contains(a.Key, name) {
				p.Default = nil
			}
		}
	}
	return s
}

func argSchema(a *manifest.Arg) *jsonschema.Schema {
	desc := manifest.SanitizeDescription(a.Description, manifest.MaxArgDescription)
	optional := a.Optional || a.Default != nil
	base := &jsonschema.Schema{Description: desc}
	switch a.Type {
	case "text", "":
		base.Type = "string"
		if a.MaxLength > 0 {
			n := min(a.MaxLength, 100000)
			base.MaxLength = &n
		}
	case "enum":
		base.Type = "string"
		base.Enum = enumValues(a.Values)
	case "int", "bigint":
		base.Type = "integer"
		base.Minimum, base.Maximum = a.Min, a.Max
	case "number":
		base.Type = "number"
		base.Minimum, base.Maximum = a.Min, a.Max
	case "boolean":
		base.Type = "boolean"
	case "date":
		base.Type = "string"
		base.Format = "date"
	case "timestamp":
		base.Type = "string"
		base.Format = "date-time"
	case "uuid":
		base.Type = "string"
		base.Format = "uuid"
	case "user":
		base.Type = "string"
		base.Format = "uuid"
		if desc == "" {
			base.Description = "Flutics user id"
		}
	case "json":
		// any JSON value: no type constraint
	case "file":
		base.Type = "string"
		if desc == "" {
			base.Description = "Uploaded file id (from upload_file)"
		}
	default:
		base.Type = "string"
	}
	if a.Default != nil {
		if b, err := json.Marshal(a.Default); err == nil {
			base.Default = b
		}
	}
	if optional && base.Type != "" {
		base.Types = []string{base.Type, "null"}
		base.Type = ""
		if base.Enum != nil {
			base.Enum = append(base.Enum, nil)
		}
	}
	return base
}

func enumValues(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

func queryOutputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"columns":     {Type: "array", Items: &jsonschema.Schema{Type: "string"}},
			"rows":        {Type: "array", Items: &jsonschema.Schema{Type: "object"}},
			"row_count":   {Type: "integer"},
			"truncated":   {Type: "boolean"},
			"next_cursor": {Type: "string", Description: "Pass as cursor to fetch the next page (queries with a top-level order by and a unique tiebreaker are paged; unordered queries return one truncated page)."},
		},
		Required: []string{"columns", "rows", "row_count"},
	}
}

func actionOutputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"ok":            {Type: "boolean"},
			"rows_affected": {Type: "integer"},
			"id":            {Type: "string", Description: "Id of the inserted or changed row, when returned."},
		},
		Required: []string{"ok", "rows_affected"},
	}
}

// ---- scope helpers ----

// ScopeAllows reports whether a token's scopes permit an agent capability.
// Tokens created before agent scopes existed fall back to RBAC.
func ScopeAllows(scopes []string, need string) bool { return scopeAllows(scopes, need) }

func scopeAllows(scopes []string, need string) bool {
	if len(scopes) == 0 {
		return true // browser session: RBAC is the gate
	}
	hasAgent := false
	for _, s := range scopes {
		if s == "*" || s == need || (need == "agent:read" && s == "agent:write") {
			return true
		}
		if strings.HasPrefix(s, "agent:") {
			hasAgent = true
		}
	}
	// Tokens created before agent scopes existed keep working: their app
	// permissions are still intersected by the caller.
	return !hasAgent
}

func scopeApps(scopes []string) map[string]bool {
	var out map[string]bool
	for _, s := range scopes {
		if strings.HasPrefix(s, "agent:app:") {
			if out == nil {
				out = map[string]bool{}
			}
			out[strings.TrimPrefix(s, "agent:app:")] = true
		}
	}
	return out
}

func lowerSet(xs []string) map[string]bool {
	out := map[string]bool{}
	for _, x := range xs {
		out[strings.ToLower(x)] = true
	}
	return out
}

func boolPtr(v bool) *bool { return &v }
