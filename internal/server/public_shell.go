package server

import (
	"strings"

	"github.com/flutics/flutics/internal/core"
)

// publicShellConfig exposes shell/content origins to unauthenticated visitors (public app pages).
func (s *Server) publicShellConfig(c *Ctx) error {
	shellURL := s.Svc.Cfg.PublicURL
	if cellOrig, ok := cellRequestOrigin(c.R, s.Svc.Cfg); ok {
		shellURL = cellOrig
	}
	out := map[string]any{
		"content_url": s.Svc.ContentOrigin(c.R.Context()),
		"toolchain":   s.Svc.Cfg.Toolchain,
		"shell_url":   shellURL,
	}
	if s.Svc.Cfg.Cell.Mode {
		if iss := strings.TrimRight(strings.TrimSpace(s.Svc.Cfg.Cell.CPIssuer), "/"); iss != "" {
			out["central_login_url"] = iss
		}
		if ro, ok := core.RequestOrgFrom(c.R.Context()); ok {
			out["org_slug"] = string(ro.Slug)
		}
	}
	return c.OK(out)
}
