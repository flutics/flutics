package server

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func (s *Server) exportWorkspaceData(c *Ctx) error {
	ctx := c.R.Context()
	audit := func(outcome string, httpStatus int, extra map[string]any) {
		meta := map[string]any{"workspace": c.WS.Slug}
		for k, v := range extra {
			meta[k] = v
		}
		s.Svc.AuditWithOutcome(ctx, c.WS.ID, c.P.UserID, "workspace.export", c.WS.Slug, outcome, httpStatus, meta)
	}

	if err := c.Need(rbac.WorkspacesUpdate); err != nil {
		audit("forbidden", 403, map[string]any{"permission": rbac.WorkspacesUpdate})
		return err
	}
	if err := c.Need(rbac.AppsRead); err != nil {
		audit("forbidden", 403, map[string]any{"permission": rbac.AppsRead})
		return err
	}
	if !s.Svc.Limiter.Allow(ctx, "wsexport:"+c.WS.ID, 3, time.Hour) {
		audit("rate_limited", 429, nil)
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}

	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		audit("error", 500, nil)
		return err
	}

	w := c.W
	rc := http.NewResponseController(w)
	extend := func() error {
		if err := rc.SetWriteDeadline(time.Now().Add(2 * time.Minute)); err != nil {
			if errors.Is(err, http.ErrNotSupported) {
				return nil
			}
			return err
		}
		return nil
	}
	if err := extend(); err != nil {
		audit("error", 500, nil)
		return err
	}

	filename := fmt.Sprintf("flutics-%s-export-%s.zip", c.WS.Slug, time.Now().UTC().Format("2006-01-02"))
	// Headers go out with the first byte, so a failure before any output
	// (app listing, runtime load) is still a normal JSON error response.
	start := func() {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	}

	sum, err := s.Svc.ExportWorkspaceData(ctx, c.WS.ID, c.WS.Slug, id, &extendWriter{w: w, extend: extend, start: start})
	if err != nil {
		st := 500
		if e, ok := core.AsError(err); ok {
			st = e.Status
		}
		audit("error", st, map[string]any{
			"apps": sum.Apps, "tables": sum.Tables, "rows": sum.Rows, "bytes": sum.Bytes, "truncated": sum.Truncated,
		})
		return err
	}
	audit("ok", 200, map[string]any{
		"apps": sum.Apps, "tables": sum.Tables, "rows": sum.Rows, "bytes": sum.Bytes, "truncated": sum.Truncated,
	})
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	return nil
}

type extendWriter struct {
	w      io.Writer
	extend func() error
	start  func()
	begun  bool
}

func (e *extendWriter) Write(p []byte) (int, error) {
	if !e.begun {
		e.begun = true
		e.start()
	}
	if err := e.extend(); err != nil {
		return 0, err
	}
	return e.w.Write(p)
}
