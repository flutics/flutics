package server

import (
	"context"
	"errors"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/updater"
)

func (s *Server) updater() *updater.Updater {
	if s.Upd != nil {
		return s.Upd
	}
	return updater.New(s.Svc, s.log)
}

func (s *Server) getUpdate(c *Ctx) error {
	st, err := s.updater().GetStatus(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(st)
}

func (s *Server) postUpdateCheck(c *Ctx) error {
	u := s.updater()
	err := u.ForceCheck(c.R.Context())
	if err != nil {
		switch {
		case errors.Is(err, updater.ErrForceThrottled), errors.Is(err, updater.ErrForceBusy):
			return &core.Error{Status: 429, Msg: err.Error()}
		case errors.Is(err, updater.ErrNoUpdateImage):
			return &core.Error{Status: 400, Msg: err.Error()}
		default:
			return err
		}
	}
	st, err := u.GetStatus(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(st)
}

func (s *Server) postUpdateApply(c *Ctx) error {
	u := s.updater()
	st, err := u.GetStatus(c.R.Context())
	if err != nil {
		return err
	}
	if !st.ApplyAvailable {
		return c.JSON(503, map[string]any{"error": "update apply is not configured"})
	}
	if !st.UpdateAvailable {
		return c.JSON(409, map[string]any{"error": "no update available"})
	}
	path, err := u.BeginApply(c.R.Context(), c.P.UserID)
	if err != nil {
		if errors.Is(err, updater.ErrNotConfigured) {
			return c.JSON(503, map[string]any{"error": "update apply is not configured"})
		}
		if errors.Is(err, updater.ErrApplyInProgress) {
			return c.JSON(409, map[string]any{"error": "update already in progress"})
		}
		if e, ok := core.AsError(err); ok {
			return c.JSON(e.Status, core.APIErrorBody(e))
		}
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.R.Context()), 10*time.Minute)
		defer cancel()
		if err := u.FinishApply(ctx); err != nil {
			s.log.Error("update apply watchtower", "err", err)
		}
	}()
	return c.JSON(202, map[string]any{"snapshot": path, "status": "started"})
}
