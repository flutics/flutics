package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
)

func parseAuditFilter(c *Ctx) core.AuditFilter {
	q := c.R.URL.Query()
	f := core.AuditFilter{WorkspaceID: c.WS.ID, Action: q.Get("event"), Actor: q.Get("actor"),
		ActorKind: q.Get("actor_kind"), Client: q.Get("client")}
	switch q.Get("agent") {
	case "1", "true", "yes":
		f.Agent = true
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

func (s *Server) auditMeta(c *Ctx) error {
	types, err := s.Svc.ListAuditEventTypes(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"events": types})
}

func (s *Server) auditExport(c *Ctx) error {
	format := c.R.URL.Query().Get("format")
	if format != "csv" && format != "jsonl" {
		return &core.Error{Status: 400, Msg: "format must be csv or jsonl"}
	}
	f := parseAuditFilter(c)
	w := c.W
	rc := http.NewResponseController(w)
	extend := func() error {
		// ponytail: 2m per chunk; long exports rely on repeated extensions, not one global deadline.
		if err := rc.SetWriteDeadline(time.Now().Add(2 * time.Minute)); err != nil {
			if errors.Is(err, http.ErrNotSupported) {
				return nil
			}
			return err
		}
		return nil
	}
	if err := extend(); err != nil {
		return err
	}
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="audit.csv"`)
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", `attachment; filename="audit.jsonl"`)
	}
	w.WriteHeader(http.StatusOK)
	err := s.Svc.ExportAudit(c.R.Context(), f, format, w, extend)
	if err != nil {
		return err
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	return nil
}
