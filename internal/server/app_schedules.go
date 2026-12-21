package server

import (
	"github.com/flutics/flutics/internal/core"
)

func (s *Server) listAppSchedules(c *Ctx) error {
	out, err := s.Svc.ListAppSchedules(c.R.Context(), c.WS.ID, c.Param("slug"))
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"schedules": out})
}

func (s *Server) setAppSchedule(c *Ctx) error {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Enabled == nil {
		return &core.Error{Status: 400, Msg: "enabled is required"}
	}
	if err := s.Svc.SetAppSchedule(c.R.Context(), c.WS.ID, c.Param("slug"), c.Param("name"), *in.Enabled, c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) runAppSchedule(c *Ctx) error {
	sch, err := s.Svc.RunAppScheduleNow(c.R.Context(), c.WS.ID, c.Param("slug"), c.Param("name"), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(sch)
}
