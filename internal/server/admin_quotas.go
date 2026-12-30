package server

import (
	"github.com/flutics/flutics/internal/core"
)

func (s *Server) getAdminUsage(c *Ctx) error {
	scope := c.R.URL.Query().Get("scope")
	scopeID := c.R.URL.Query().Get("scope_id")
	metric := c.R.URL.Query().Get("metric")
	if metric == "" {
		metric = core.QuotaQueriesPerMinute
	}
	sc := core.QuotaScope{}
	if scope == "workspace" {
		sc.WorkspaceID = scopeID
	}
	sum, err := s.Svc.UsageSummary(c.R.Context(), scope, scopeID, metric, sc)
	if err != nil {
		return err
	}
	return c.OK(sum)
}

func (s *Server) listAdminQuotas(c *Ctx) error {
	scope := c.R.URL.Query().Get("scope")
	scopeID := c.R.URL.Query().Get("scope_id")
	items, err := s.Svc.ListQuotas(c.R.Context(), scope, scopeID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"items": items})
}

func (s *Server) putAdminQuota(c *Ctx) error {
	var in struct {
		Scope   string `json:"scope"`
		ScopeID string `json:"scope_id"`
		Metric  string `json:"metric"`
		Limit   int64  `json:"limit"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Scope == "" || in.Metric == "" {
		return &core.Error{Status: 400, Msg: "scope and metric are required"}
	}
	if err := s.Svc.SetQuota(c.R.Context(), in.Scope, in.ScopeID, in.Metric, in.Limit); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "quota.update", in.Scope+":"+in.ScopeID, map[string]any{"metric": in.Metric, "limit": in.Limit})
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) listWorkspaceQuotas(c *Ctx) error {
	if err := c.Need("workspaces:update"); err != nil {
		return err
	}
	apps, err := s.Svc.ListApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	appIDs := make([]string, 0, len(apps))
	for _, a := range apps {
		if a.Kind == "app" {
			appIDs = append(appIDs, a.ID)
		}
	}
	items, err := s.Svc.ListWorkspaceQuotas(c.R.Context(), c.WS.ID, appIDs)
	if err != nil {
		return err
	}
	users, err := s.Svc.ListMembers(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	metrics := []string{
		core.QuotaStorageBytes, core.QuotaUploadCount, core.QuotaQueriesPerMinute, core.QuotaActionsPerMinute, core.QuotaDeliveriesPerMinute,
		core.QuotaAppsPerWorkspace, core.QuotaUsersPerWorkspace,
	}
	bars := []map[string]any{}
	sc := core.QuotaScope{WorkspaceID: c.WS.ID}
	for _, m := range metrics {
		sum, err := s.Svc.UsageSummary(c.R.Context(), "workspace", c.WS.ID, m, sc)
		if err != nil {
			return err
		}
		bars = append(bars, sum)
	}
	appOpts := []map[string]string{}
	for _, a := range apps {
		if a.Kind == "app" {
			appOpts = append(appOpts, map[string]string{"id": a.ID, "slug": a.Slug, "name": a.Name})
		}
	}
	userOpts := []map[string]string{}
	for _, u := range users {
		userOpts = append(userOpts, map[string]string{"id": u.ID, "email": u.Email, "name": u.Name})
	}
	return c.OK(map[string]any{"quotas": items, "usage": bars, "apps": appOpts, "users": userOpts})
}

func (s *Server) putWorkspaceQuota(c *Ctx) error {
	if err := c.Need("workspaces:update"); err != nil {
		return err
	}
	var in struct {
		Scope   string `json:"scope"`
		ScopeID string `json:"scope_id"`
		Metric  string `json:"metric"`
		Limit   int64  `json:"limit"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	scope, scopeID := in.Scope, in.ScopeID
	switch scope {
	case "", "workspace":
		scope, scopeID = "workspace", c.WS.ID
	case "app":
		apps, err := s.Svc.ListApps(c.R.Context(), c.WS.ID)
		if err != nil {
			return err
		}
		found := ""
		for _, a := range apps {
			if a.ID == scopeID || a.Slug == scopeID {
				found = a.ID
				break
			}
		}
		if found == "" {
			return &core.Error{Status: 404, Msg: "app not found in workspace"}
		}
		scopeID = found
	case "user":
		if !s.Svc.IsMember(c.R.Context(), c.WS.ID, scopeID) {
			return &core.Error{Status: 400, Msg: "user is not in this workspace"}
		}
	case "platform":
		return &core.Error{Status: 403, Msg: "platform quotas can only be set by instance administrators"}
	default:
		return &core.Error{Status: 400, Msg: "scope must be workspace, app or user"}
	}
	if err := s.Svc.SetWorkspaceQuota(c.R.Context(), c.WS.ID, scope, scopeID, in.Metric, in.Limit); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "quota.update", scope+":"+scopeID, map[string]any{"metric": in.Metric, "limit": in.Limit})
	return c.OK(map[string]any{"ok": true})
}
