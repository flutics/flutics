package server

// publicShellConfig exposes shell/content origins to unauthenticated visitors (public app pages).
func (s *Server) publicShellConfig(c *Ctx) error {
	shellURL := s.Svc.Cfg.PublicURL
	if cellOrig, ok := cellRequestOrigin(c.R, s.Svc.Cfg); ok {
		shellURL = cellOrig
	}
	return c.OK(map[string]any{
		"content_url": s.Svc.Cfg.ContentURL,
		"toolchain":   s.Svc.Cfg.Toolchain,
		"shell_url":   shellURL,
	})
}
