package server

import (
	"github.com/meadow-platform/meadow/internal/cluster"
)

func (s *Server) getTelemetry(c *Ctx) error {
	st, err := s.telemetry().GetStatus(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(st)
}

func (s *Server) putTelemetry(c *Ctx) error {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return c.JSON(400, map[string]any{"error": "enabled is required"})
	}
	t := s.telemetry()
	if err := t.SetEnabled(c.R.Context(), *in.Enabled, c.P.UserID); err != nil {
		return err
	}
	st, err := t.GetStatus(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(st)
}

// getCluster lists running instances and the shared backends (instance admins).
func (s *Server) getCluster(c *Ctx) error {
	ctx := c.R.Context()
	inst, err := cluster.List(ctx, s.Svc.DB)
	if err != nil {
		return err
	}
	out := map[string]any{"instance": s.Node, "instances": inst, "rate_limit": s.Svc.Limiter.Kind(), "storage": s.Svc.Store.Describe()}
	if s.Svc.Bus != nil {
		out["events"] = s.Svc.Bus.Queue().Kind()
	}
	var pending int
	s.Svc.DB.QueryRow(ctx, `select count(*) from meadow.event_outbox where processed_at is null`).Scan(&pending)
	out["outbox_pending"] = pending
	return c.OK(out)
}

func (s *Server) getUploadUsage(c *Ctx) error {
	rows, err := s.Svc.UploadUsage(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"apps": rows})
}
