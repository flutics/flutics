package server

import (
	"log/slog"
	"net/http"

	"github.com/flutics/flutics/internal/cell"
)

func (s *Server) mountCellAdmin(mux *http.ServeMux) {
	tok, err := cell.ParseAdminTokenSHA256(s.Svc.Cfg.Cell.AdminTokenSHA256)
	if err != nil && s.Svc.Cfg.Cell.Mode {
		s.log.Warn("cell admin token misconfigured", "err", err)
	}
	a := &cell.Admin{Svc: s.Svc, TokenSHA256: tok, OperatorLogs: s.OperatorLogs}
	a.Mount(mux, s.Svc.Cfg.Cell.Mode)
}

func (s *Server) logCellAdmin() *slog.Logger { return s.log }
