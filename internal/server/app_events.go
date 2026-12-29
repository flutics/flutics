package server

import (
	"strconv"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func (s *Server) appEvents(c *Ctx) error {
	out, err := s.Svc.EventOverview(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

// appEventState gives an app the event types and subscriptions of its workspace
// with counters, the last run and its status (no payloads), for dashboards such
// as an automations page. It needs workspaces:update, like the admin route.
func (s *Server) appEventState(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	perms, err := rbac.Effective(c.R.Context(), s.Svc.DB, c.P.UserID, a.WorkspaceID)
	if err != nil {
		return err
	}
	if !perms.Has(rbac.WorkspacesUpdate) {
		return &core.Error{Status: 403, Msg: "missing permission " + rbac.WorkspacesUpdate}
	}
	out, err := s.Svc.EventOverview(c.R.Context(), a.WorkspaceID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) appEventDeliveries(c *Ctx) error {
	q := c.R.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := s.Svc.EventDeliveries(c.R.Context(), c.WS.ID, q.Get("status"), limit)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"deliveries": out})
}

func (s *Server) setEventSubscription(c *Ctx) error {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return &core.Error{Status: 400, Msg: "enabled is required"}
	}
	if err := s.Svc.SetEventSubscription(c.R.Context(), c.WS.ID, c.Param("id"), *in.Enabled, c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) retryEventDelivery(c *Ctx) error {
	if err := s.Svc.RetryEventDelivery(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) appEventOwn(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	out, err := s.Svc.EventOwnSubscriptions(c.R.Context(), a.WorkspaceID, a.ID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"subscriptions": out})
}

func (s *Server) appEventOwnDeliveries(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	q := c.R.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	deliveries, published, err := s.Svc.EventOwnDeliveries(c.R.Context(), a.WorkspaceID, a.ID, q.Get("status"), limit)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"deliveries": deliveries, "published": published})
}

func (s *Server) replayEvent(c *Ctx) error {
	n, err := s.Svc.ReplayEvent(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"deliveries": n})
}
