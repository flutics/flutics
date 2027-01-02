package server

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/agenttools"
	"github.com/flutics/flutics/internal/core"
)

const agentToolsTTL = 15 * time.Second

func purgeExpiredAgentTools(m map[string]agentToolsCacheEntry) {
	for k, e := range m {
		if time.Since(e.at) >= agentToolsTTL {
			delete(m, k)
		}
	}
}

func agentScopes(p *Principal) []string {
	if p == nil {
		return nil
	}
	if p.Token != nil {
		return p.Token.Scopes
	}
	if p.OAuth != nil {
		return p.OAuth.Scopes
	}
	return nil
}

func agentTokenID(p *Principal) string {
	if p == nil {
		return ""
	}
	if p.Token != nil {
		return p.Token.ID
	}
	if p.OAuth != nil {
		return p.OAuth.ID
	}
	return ""
}

func agentGroups(s *Server, c *Ctx) []string {
	u, err := s.Svc.GetUser(c.R.Context(), c.P.UserID)
	if err != nil {
		return nil
	}
	id, err := s.Svc.LoadIdentityForUser(c.R.Context(), u, c.WS.ID)
	if err != nil {
		return nil
	}
	return id.Groups
}

func agentNotExposedErr() *core.Error {
	return &core.Error{Status: 403, Code: "not_exposed",
		Msg: "Not exposed to agents. Check: the app or item agent flag (agent: all or true), workspace agent access and writes, your token scopes (agent:read/agent:write, app scope) and permissions, and any required group."}
}

func toAgentSettings(in core.AgentSettings) agenttools.Settings {
	return agenttools.Settings{
		Enabled:            in.Enabled,
		Writes:             in.Writes,
		ConfirmDestructive: in.ConfirmDestructive,
		Apps:               in.Apps,
		BudgetPerHour:      in.BudgetPerHour,
	}
}

func toAgentApps(in []*core.AgentApp) []agenttools.App {
	out := make([]agenttools.App, 0, len(in))
	for _, a := range in {
		out = append(out, agenttools.App{Slug: a.Slug, Name: a.Name, Description: a.Description, Owner: a.Owner, Manifest: a.Manifest})
	}
	return out
}

// agentRegistry builds (or reuses) the caller's tool list. The cache key
// includes the effective permissions, scopes and identity so a permission
// change can never leak another user's tools; publish and settings changes
// clear the cache through InvalidateAgentTools.
func (s *Server) agentRegistry(c *Ctx, useCache bool) ([]*agenttools.Tool, []agenttools.App, core.AgentSettings, string, error) {
	settings, err := s.Svc.GetAgentSettings(c.R.Context(), c.WS.ID)
	if err != nil {
		return nil, nil, settings, "", err
	}
	scopes := agentScopes(c.P)
	groups := agentGroups(s, c)
	key := c.WS.ID + "|" + c.P.UserID + "|" + agentTokenID(c.P) + "|" + strings.Join(scopes, ",") + "|" + strings.Join(c.Perms.List(), ",") + "|" + strings.Join(groups, ",")

	if useCache {
		s.agentToolsMu.Lock()
		if e, ok := s.agentToolsCache[key]; ok && time.Since(e.at) < agentToolsTTL {
			s.agentToolsMu.Unlock()
			return e.tools, e.apps, settings, key, nil
		}
		s.agentToolsMu.Unlock()
	}

	raw, err := s.Svc.AgentApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return nil, nil, settings, key, err
	}
	if c.Shared {
		filtered := make([]*core.AgentApp, 0, len(raw))
		for _, a := range raw {
			ref, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), a.Slug)
			if err != nil || !s.Svc.UserHasShareOnApp(c.R.Context(), c.P.UserID, ref.ID) {
				continue
			}
			filtered = append(filtered, a)
		}
		raw = filtered
	}
	apps := toAgentApps(raw)
	layout := s.Svc.GetLayout(c.R.Context(), c.P.UserID, c.WS.ID)
	pinned := map[string]bool{}
	for _, it := range layout.Sidebar {
		if it.Type == "app" {
			pinned[it.Ref] = true
		}
	}
	tools := agenttools.Build(agenttools.BuildInput{
		Perms:    c.Perms,
		Scopes:   scopes,
		Groups:   groups,
		Settings: toAgentSettings(settings),
		Apps:     apps,
		Pinned:   pinned,
		Shared:   c.Shared,
	})
	s.agentToolsMu.Lock()
	if s.agentToolsCache == nil {
		s.agentToolsCache = map[string]agentToolsCacheEntry{}
	}
	purgeExpiredAgentTools(s.agentToolsCache)
	if len(s.agentToolsCache) >= 256 { // full: drop any one entry
		for k := range s.agentToolsCache {
			delete(s.agentToolsCache, k)
			break
		}
	}
	s.agentToolsCache[key] = agentToolsCacheEntry{tools: tools, apps: apps, at: time.Now()}
	s.agentToolsMu.Unlock()
	return tools, apps, settings, key, nil
}

// agentTools is GET /api/v1/workspaces/{ws}/agent/tools.
func (s *Server) agentTools(c *Ctx) error {
	tools, apps, settings, _, err := s.agentRegistry(c, true)
	if err != nil {
		return err
	}
	layout := s.Svc.GetLayout(c.R.Context(), c.P.UserID, c.WS.ID)
	pinned := map[string]bool{}
	for _, it := range layout.Sidebar {
		if it.Type == "app" {
			pinned[it.Ref] = true
		}
	}
	mode := agenttools.ToolMode(c.R.URL.Query().Get("tools"), tools, pinned)
	tools = agenttools.FilterMode(mode, tools, pinned)
	summary := agenttools.Summary(tools, apps)
	return c.OK(map[string]any{
		"workspace": c.WS.Slug,
		"mode":      mode,
		"tools":     tools,
		"apps":      summary,
		"settings":  settings,
	})
}

// agentCallIn is POST /api/v1/workspaces/{ws}/agent/call.
type agentCallIn struct {
	App       string         `json:"app"`
	Kind      string         `json:"kind"`
	ID        string         `json:"id"`
	Args      map[string]any `json:"args"`
	Cursor    string         `json:"cursor"`
	Confirmed bool           `json:"confirmed"`
}

func (s *Server) agentCall(c *Ctx) error {
	var in agentCallIn
	if err := c.Bind(&in); err != nil {
		return err
	}
	in.App = strings.TrimSpace(in.App)
	in.ID = strings.TrimSpace(in.ID)
	var kind string
	switch strings.ToLower(strings.TrimSpace(in.Kind)) {
	case "query", "queries":
		kind = agenttools.Query
	case "action", "actions":
		kind = agenttools.Action
	default:
		return &core.Error{Status: 400, Msg: "kind must be query or action"}
	}
	if in.App == "" || in.ID == "" {
		return &core.Error{Status: 400, Msg: "app and id are required"}
	}
	if in.Args == nil {
		in.Args = map[string]any{}
	}
	ctx := c.R.Context()
	app, err := s.Svc.FindAppInWorkspace(ctx, core.WorkspaceID(c.WS.ID), in.App)
	if err != nil {
		return core.ErrNotFound
	}
	tools, _, settings, _, err := s.agentRegistry(c, false)
	if err != nil {
		return err
	}
	// Imported actions are registry tools of the importing app (id = the
	// "<exporter>.<action>" import ref), so Find applies the same policy,
	// scopes and confirmation as for local actions.
	t := agenttools.Find(tools, app.Slug, kind, in.ID)
	if t == nil {
		return agentNotExposedErr()
	}
	if t.Confirm && !in.Confirmed {
		return &core.Error{Status: 409, Code: "confirmation_required",
			Msg:    "this action needs explicit confirmation",
			Detail: map[string]any{"app": app.Slug, "action": in.ID, "description": t.Description}}
	}
	if err := s.spendAgentBudget(c, settings); err != nil {
		return err
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	start := time.Now()
	var res *core.Result
	offset := 0
	if kind == agenttools.Query {
		page := s.Svc.Cfg.AgentPageRows
		if page <= 0 {
			page = 100
		}
		if in.Cursor != "" {
			if offset, err = s.Svc.AgentCursorOffset(in.Cursor, app.ID, in.ID, in.Args); err != nil {
				return err
			}
		}
		res, err = s.Svc.RunQueryPage(ctx, app.ID, in.ID, in.Args, id, &core.AgentQueryOptions{PageSize: page, Offset: offset})
	} else {
		res, err = s.Svc.RunAction(ctx, app.ID, in.ID, in.Args, id, nil)
	}
	if err != nil {
		return err
	}
	removed := trimAgentResult(res, s.Svc.Cfg.AgentResultBytes)
	if kind == agenttools.Query && res.Paged && removed > 0 && len(res.Rows) > 0 {
		// The kept rows are a prefix of the page, so continue at the original
		// offset plus the rows actually returned; nothing is skipped.
		res.HasMore = true
		res.NextCursor = s.Svc.AgentCursor(app.ID, in.ID, in.Args, offset+len(res.Rows))
	}
	out := map[string]any{"app": app.Slug, "kind": kind, "id": in.ID}
	b, _ := json.Marshal(res)
	var fields map[string]any
	json.Unmarshal(b, &fields)
	for k, v := range fields {
		out[k] = v
	}
	if kind == agenttools.Action {
		out["ok"] = true
		out["rows_affected"] = res.RowCount
	}
	meta := map[string]any{"app": app.Slug, "kind": kind, "id": in.ID, "rows": res.RowCount, "ms": time.Since(start).Milliseconds()}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "agent.call", app.Slug+"."+in.ID, meta)
	return c.OK(out)
}

// agentUploadIn is POST /api/v1/workspaces/{ws}/agent/upload.
type agentUploadIn struct {
	App      string `json:"app"`
	Action   string `json:"action"`
	Field    string `json:"field"`
	Filename string `json:"filename"`
	Content  []byte `json:"content_base64"`
}

// agentUpload stages a file for a file argument of an agent-exposed action. The
// action must be in the caller's tool list, so the same exposure, scope and
// permission checks apply as for running it.
func (s *Server) agentUpload(c *Ctx) error {
	var in agentUploadIn
	// Not c.Bind: its 1 MiB cap is below the upload limit. The server middleware
	// already caps the request body.
	if err := json.NewDecoder(c.R.Body).Decode(&in); err != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON body or file too large"}
	}
	if in.App == "" || in.Action == "" || in.Field == "" || len(in.Content) == 0 {
		return &core.Error{Status: 400, Msg: "app, action, field and content_base64 are required"}
	}
	ctx := c.R.Context()
	app, err := s.Svc.FindAppInWorkspace(ctx, core.WorkspaceID(c.WS.ID), in.App)
	if err != nil {
		return core.ErrNotFound
	}
	if err := s.ensureRTApp(ctx, app); err != nil {
		return err
	}
	tools, _, settings, _, err := s.agentRegistry(c, false)
	if err != nil {
		return err
	}
	if agenttools.Find(tools, app.Slug, agenttools.Action, in.Action) == nil {
		return agentNotExposedErr()
	}
	if err := s.spendAgentBudget(c, settings); err != nil {
		return err
	}
	if !s.Svc.Limiter.Allow(ctx, "upload:ip:"+s.clientIP(c.R), 30, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	policy, err := s.Svc.UploadPolicyFor(ctx, app.ID, in.Action, in.Field, id)
	if err != nil {
		return err
	}
	uploadID, err := s.Svc.StageUpload(ctx, app.ID, in.Action, in.Field, in.Filename, "", bytes.NewReader(in.Content), policy, id)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"id": uploadID})
}

// spendAgentBudget counts one tool call against the token's hourly budget.
func (s *Server) spendAgentBudget(c *Ctx, settings core.AgentSettings) error {
	if mcpLoopbackFrom(c.R.Context()) {
		return nil // MCP ToolHook.Before already charged this call
	}
	return s.spendAgentBudgetForPrincipal(c.R.Context(), c.P, settings)
}

func (s *Server) spendAgentBudgetForPrincipal(ctx context.Context, p *Principal, settings core.AgentSettings) error {
	budget := settings.BudgetPerHour
	if budget <= 0 {
		budget = core.DefaultAgentSettings().BudgetPerHour
	}
	if !s.Svc.Limiter.Allow(ctx, core.AgentBudgetKey(p.UserID, agentTokenID(p)), budget, time.Hour) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "agent tool budget exceeded (retry after an hour)", RetryAfter: 3600}
	}
	return nil
}

func (s *Server) agentSettingsForMCP(ctx context.Context, p *Principal, workspaceSlug string) (core.AgentSettings, error) {
	wsID := ""
	if workspaceSlug != "" {
		if ws, err := s.Svc.GetWorkspace(ctx, workspaceSlug); err == nil {
			wsID = ws.ID
		}
	}
	if wsID == "" && p != nil {
		if p.Token != nil && p.Token.WorkspaceID != nil {
			wsID = *p.Token.WorkspaceID
		} else if p.OAuth != nil && p.OAuth.WorkspaceID != nil {
			wsID = *p.OAuth.WorkspaceID
		}
	}
	if wsID == "" {
		return core.DefaultAgentSettings(), nil
	}
	return s.Svc.GetAgentSettings(ctx, wsID)
}

// trimAgentResult keeps one tool result under the configured byte cap and
// returns how many rows it removed (from the end). It keeps at least one row so
// a paged query always advances: the caller rebuilds the continuation cursor
// from the rows actually returned instead of dropping it.
func trimAgentResult(res *core.Result, max int) int {
	if res == nil || max <= 0 || len(res.Rows) == 0 {
		return 0
	}
	b, _ := json.Marshal(res)
	if len(b) <= max {
		return 0
	}
	before := len(res.Rows)
	res.Truncated = true
	res.Reason = "bytes"
	for len(res.Rows) > 1 {
		res.Rows = res.Rows[:len(res.Rows)/2]
		res.RowCount = len(res.Rows)
		b, _ = json.Marshal(res)
		if len(b) <= max {
			break
		}
	}
	res.RowCount = len(res.Rows)
	return before - len(res.Rows)
}

// agentSettingsGet is GET /api/v1/workspaces/{ws}/agent/settings.
func (s *Server) agentSettingsGet(c *Ctx) error {
	in, err := s.Svc.GetAgentSettings(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(in)
}

// agentSettingsPut is PUT /api/v1/workspaces/{ws}/agent/settings.
func (s *Server) agentSettingsPut(c *Ctx) error {
	var in core.AgentSettings
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.BudgetPerHour < 0 {
		return &core.Error{Status: 400, Msg: "budget_per_hour must be positive"}
	}
	if err := s.Svc.SetAgentSettings(c.R.Context(), c.WS.ID, in); err != nil {
		return err
	}
	s.InvalidateAgentTools()
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "workspace.agent_settings.update", c.WS.Slug, map[string]any{
		"enabled": in.Enabled, "writes": in.Writes, "confirm_destructive": in.ConfirmDestructive, "budget_per_hour": in.BudgetPerHour,
	})
	out, err := s.Svc.GetAgentSettings(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(out)
}
