package server

import (
	"github.com/meadow-platform/meadow/internal/core"
)

func (s *Server) getWorkspaceEmail(c *Ctx) error {
	out, err := s.Svc.GetWorkspaceEmailSettings(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) putWorkspaceEmail(c *Ctx) error {
	var body core.WorkspaceEmailView
	if err := c.Bind(&body); err != nil {
		return err
	}
	out, err := s.Svc.SaveWorkspaceEmailSettings(c.R.Context(), c.WS.ID, body, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) listEmailOutbox(c *Ctx) error {
	out, err := s.Svc.ListEmailOutbox(c.R.Context(), c.WS.ID, 100)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"items": out})
}

func (s *Server) retryEmailOutbox(c *Ctx) error {
	if err := s.Svc.RetryEmailOutbox(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) cancelEmailOutbox(c *Ctx) error {
	if err := s.Svc.CancelEmailOutbox(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) testWorkspaceEmail(c *Ctx) error {
	var body struct {
		To     string         `json:"to"`
		Config map[string]any `json:"config"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	cfg := body.Config
	if cfg == nil {
		ws, err := s.Svc.GetWorkspaceEmailSettings(c.R.Context(), c.WS.ID)
		if err != nil {
			return err
		}
		cfg = map[string]any{"smtp": ws.SMTP, "from_address": ws.FromAddress}
	}
	res, err := s.Svc.TestInstanceEmail(c.R.Context(), cfg, body.To, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(res)
}
