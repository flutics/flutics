package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/approute"
)

// AllocContentPath is the per-app iframe path on the content origin: /w/{workspace}/apps/{slug}.
func AllocContentPath(_ context.Context, _ querier, _ WorkspaceID, wsSlug string, slug AppSlug) (string, error) {
	return approute.ContentPath(wsSlug, string(slug)), nil
}

// fillAppLinks sets url, content_url, and public_url on catalog app metadata.
func (s *Service) fillAppLinks(ctx context.Context, a *AppInfo) {
	if a.Kind != "app" {
		return
	}
	a.URL = approute.ShellURL(s.Cfg.PublicURL, a.WorkspaceSlug, a.Slug)
	var cp string
	if err := s.DB.QueryRow(ctx, `select content_path from meadow.apps where id = $1`, a.ID).Scan(&cp); err != nil {
		return
	}
	a.ContentURL = strings.TrimRight(s.Cfg.ContentURL, "/") + cp + "/"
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
