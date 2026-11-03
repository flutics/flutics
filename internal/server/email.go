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
		To string `json:"to"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	res, err := s.Svc.TestWorkspaceEmail(c.R.Context(), c.WS.ID, body.To, c.P.UserID)
	if err != nil {
		return err
	}
	if e := emailTestFailure(res); e != nil {
		return e
	}
	return c.OK(res)
}

// emailTestFailure turns a failed test send into a non-2xx error (502 when the
// relay was contacted, 422 for local config problems) carrying the result as detail.
func emailTestFailure(res *core.TestResult) error {
	if res == nil || res.OK {
		return nil
	}
	status := 422
	if res.Backend != "" {
		status = 502
	}
	return &core.Error{Status: status, Code: "email_test_failed", Msg: res.Error, Detail: res}
}
