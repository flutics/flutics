package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/approute"
)

// AllocContentPath picks the content-origin path for a new app. The first app
// with a slug instance-wide keeps /apps/{slug}; later apps with the same slug
// get /apps/{workspace}/{slug}.
func AllocContentPath(ctx context.Context, q querier, wsSlug, slug string) (string, error) {
	var n int
	if err := q.QueryRow(ctx, `select count(*)::int from meadow.apps where slug = $1`, slug).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		return "/apps/" + slug, nil
	}
	return "/apps/" + wsSlug + "/" + slug, nil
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
