package server

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"time"

	"github.com/flutics/flutics/internal/core"
)

func (s *Server) adminExportUserData(c *Ctx) error {
	if c.P.UserID == c.Param("id") {
		return &core.Error{Status: 400, Msg: "export your own data from Settings"}
	}
	ctx := c.R.Context()
	u, err := s.Svc.GetUser(ctx, c.Param("id"))
	if err != nil {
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
		return err
	}
	filename := fmt.Sprintf("flutics-user-%s-%s.zip", u.ID, time.Now().UTC().Format("2006-01-02"))
	start := func() {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	}
	sum, err := s.Svc.ExportUserData(ctx, u.ID, &extendWriter{w: w, extend: extend, start: start})
	if err != nil {
		st := 500
		if e, ok := core.AsError(err); ok {
			st = e.Status
		}
		s.Svc.AuditWithOutcome(ctx, "", c.P.UserID, "user.export", u.ID, "error", st, nil)
		return err
	}
	s.Svc.Audit(ctx, "", c.P.UserID, "", "user.export", u.ID, map[string]any{
		"audit_rows": sum.AuditRows, "app_tables": sum.AppTables, "app_rows": sum.AppRows, "truncated": sum.Truncated,
	})
	return nil
}

func (s *Server) adminAnonymizeUser(c *Ctx) error {
	targetID := c.Param("id")
	if c.P.UserID == targetID {
		return &core.Error{Status: 400, Msg: "you cannot anonymize yourself"}
	}
	ctx := c.R.Context()
	report, err := s.Svc.AnonymizeUser(ctx, targetID)
	if err != nil {
		st := 500
		if e, ok := core.AsError(err); ok {
			st = e.Status
		}
		s.Svc.AuditWithOutcome(ctx, "", c.P.UserID, "user.anonymize", targetID, "error", st, nil)
		return err
	}
	s.Svc.Audit(ctx, "", c.P.UserID, "", "user.anonymize", targetID, map[string]any{
		"app_references": len(report.AppReferences),
		"audit_scrubbed": report.AuditRowsScrubbed,
	})
	return c.OK(report)
}
