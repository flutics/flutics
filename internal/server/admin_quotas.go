package server

import (
	"github.com/flutics/meadow/internal/core"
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
	items, err := s.Svc.ListQuotas(c.R.Context(), "workspace", c.WS.ID)
	if err != nil {
		return err
	}
	metrics := []string{
		core.QuotaStorageBytes, core.QuotaUploadCount, core.QuotaQueriesPerMinute, core.QuotaActionsPerMinute,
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
	return c.OK(map[string]any{"quotas": items, "usage": bars})
}

func (s *Server) putWorkspaceQuota(c *Ctx) error {
	if err := c.Need("workspaces:update"); err != nil {
		return err
	}
	var in struct {
		Metric string `json:"metric"`
		Limit  int64  `json:"limit"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.SetQuota(c.R.Context(), "workspace", c.WS.ID, in.Metric, in.Limit); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "quota.update", c.WS.Slug, map[string]any{"metric": in.Metric, "limit": in.Limit})
	return c.OK(map[string]any{"ok": true})
}
