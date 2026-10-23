package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/approute"
)

// fillAppLinks sets url, content_url, and public_url on catalog app metadata.
func (s *Service) fillAppLinks(ctx context.Context, a *AppInfo) {
	if a.Kind != "app" {
		return
	}
	a.URL = approute.ShellURL(s.Cfg.PublicURL, a.WorkspaceSlug, a.Slug)
	a.ContentURL = strings.TrimRight(s.Cfg.ContentURL, "/") + "/apps/" + a.Slug + "/"
	aud, err := s.GetAppAudience(ctx, a.ID)
	if err != nil {
		return
	}
	m, err := s.liveManifest(ctx, a.VersionID)
	if err != nil {
		return
	}
	if m.Access.Public && aud.Mode == AudiencePublic && aud.PublicEnabled {
		a.PublicLink = approute.PublicShellURL(s.Cfg.PublicURL, a.WorkspaceSlug, a.Slug)
	}
}
