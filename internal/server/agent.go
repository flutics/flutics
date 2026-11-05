package server

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/agenttools"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

const agentToolsTTL = 15 * time.Second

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
			return e.tools, nil, settings, key, nil
		}
		s.agentToolsMu.Unlock()
	}

	raw, err := s.Svc.AgentApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return nil, nil, settings, key, err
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
	})
	s.agentToolsMu.Lock()
	if s.agentToolsCache == nil {
		s.agentToolsCache = map[string]agentToolsCacheEntry{}
	}
	s.agentToolsCache[key] = agentToolsCacheEntry{tools: tools, apps: agenttools.Summary(tools, apps), at: time.Now()}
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
	app, err := s.Svc.FindAppInWorkspace(ctx, c.WS.ID, in.App)
	if err != nil {
		return core.ErrNotFound
	}
	tools, apps, settings, _, err := s.agentRegistry(c, false)
	if err != nil {
		return err
	}
	importedAction := kind == agenttools.Action && strings.Contains(in.ID, ".")
	if importedAction {
		// Imported actions keep working through the generic tool, but only when
		// the app declares the import, writes are enabled and the caller can
		// execute actions.
		if !settings.Enabled || !settings.Writes || !c.Perms.Has(rbac.AppsExecute) || !agenttools.ScopeAllows(agentScopes(c.P), "agent:write") {
			return &core.Error{Status: 403, Msg: "agent actions are disabled for this workspace"}
		}
		ok := false
		for _, a := range apps {
			if a.Slug == app.Slug && a.Manifest != nil {
				for _, im := range a.Manifest.Imports {
					if im == in.ID {
						ok = true
					}
				}
			}
		}
		if !ok {
			return &core.Error{Status: 404, Msg: "action is not exposed to agents"}
		}
	} else {
		t := agenttools.Find(tools, app.Slug, kind, in.ID)
		if t == nil {
			return &core.Error{Status: 404, Code: "not_exposed", Msg: "this " + kind + " is not exposed to agents"}
		}
		if t.Confirm && !in.Confirmed {
			return &core.Error{Status: 409, Code: "confirmation_required",
				Msg:    "this action needs explicit confirmation",
				Detail: map[string]any{"app": app.Slug, "action": in.ID, "description": t.Description}}
		}
	}
	budget := settings.BudgetPerHour
	if budget <= 0 {
		budget = core.DefaultAgentSettings().BudgetPerHour
	}
	if !s.Svc.Limiter.Allow(ctx, core.AgentBudgetKey(c.P.UserID, agentTokenID(c.P)), budget, time.Hour) {
		e := &core.Error{Status: 429, Code: "rate_limited", Msg: "agent tool budget exceeded (retry after an hour)", RetryAfter: 3600}
		return e
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	start := time.Now()
	var res *core.Result
	if kind == agenttools.Query {
		page := s.Svc.Cfg.AgentPageRows
		if page <= 0 {
			page = 100
		}
		offset := 0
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
	trimAgentResult(res, s.Svc.Cfg.AgentResultBytes)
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

// trimAgentResult keeps one tool result under the configured byte cap.
// Truncation is explicit and clears the cursor so pages are never skipped.
func trimAgentResult(res *core.Result, max int) {
	if res == nil || max <= 0 || len(res.Rows) == 0 {
		return
	}
	b, _ := json.Marshal(res)
	if len(b) <= max {
		return
	}
	res.Truncated = true
	res.Reason = "bytes"
	res.NextCursor = ""
	res.HasMore = false
	for len(res.Rows) > 0 {
		res.Rows = res.Rows[:len(res.Rows)/2]
		res.RowCount = len(res.Rows)
		b, _ = json.Marshal(res)
		if len(b) <= max {
			return
		}
	}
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
