package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
)

func parseAdminAuditFilter(c *Ctx) core.AuditFilter {
	q := c.R.URL.Query()
	f := core.AuditFilter{Action: q.Get("action"), Actor: q.Get("actor"), AppSlug: q.Get("app"), Outcome: q.Get("outcome")}
	if v := q.Get("workspace"); v != "" {
		if ws, err := c.s.Svc.GetWorkspace(c.R.Context(), v); err == nil {
			f.WorkspaceID = ws.ID
		}
	}
	if v := q.Get("event"); v != "" {
		f.Action = v
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Limit = n
		}
	}
	if v := q.Get("cursor"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.Cursor = n
		}
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.From = &t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			f.To = &t
		}
	}
	return f
}

func (s *Server) adminAudit(c *Ctx) error {
	if c.R.URL.Query().Get("format") == "csv" {
		return s.adminAuditExport(c)
	}
	f := parseAdminAuditFilter(c)
	items, next, err := s.Svc.ListAudit(c.R.Context(), f)
	if err != nil {
		return err
	}
	out := map[string]any{"items": items, "next_cursor": next}
	if next == 0 {
		out["next_cursor"] = nil
	}
	return c.OK(out)
}

func (s *Server) adminAuditByID(c *Ctx) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return &core.Error{Status: 400, Msg: "invalid id"}
	}
	e, err := s.Svc.GetAuditEvent(c.R.Context(), id, "")
	if err != nil {
		return err
	}
	return c.OK(e)
}

func (s *Server) adminAuditExport(c *Ctx) error {
	f := parseAdminAuditFilter(c)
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
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit.csv"`)
	w.WriteHeader(http.StatusOK)
	return s.Svc.ExportAudit(c.R.Context(), f, "csv", w, extend)
}

func (s *Server) auditByID(c *Ctx) error {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return &core.Error{Status: 400, Msg: "invalid id"}
	}
	e, err := s.Svc.GetAuditEvent(c.R.Context(), id, c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(e)
}
