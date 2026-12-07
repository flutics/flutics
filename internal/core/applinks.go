package core

import (
	"context"

	"github.com/flutics/flutics/internal/approute"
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
	a.URL = s.ShellAppURL(ctx, a.WorkspaceSlug, a.Slug)
	var cp string
	if err := s.DB.QueryRow(ctx, `select content_path from flutics.apps where id = $1`, a.ID).Scan(&cp); err != nil {
		return
	}
	a.ContentURL = s.ContentOrigin(ctx) + cp + "/"
	aud, err := s.GetAppAudience(ctx, a.ID)
	if err != nil {
		return
	}
	m, err := s.liveManifest(ctx, a.VersionID)
	if err != nil {
		return
	}
	if m.Access.Public && aud.Mode == AudiencePublic && aud.PublicEnabled {
		a.PublicLink = approute.PublicShellURL(s.PublicShellOrigin(ctx), a.WorkspaceSlug, a.Slug)
	}
}

// fillAppLinksAll is fillAppLinks for a workspace's apps in constant queries.
func (s *Service) fillAppLinksAll(ctx context.Context, wsID string, apps []*AppInfo) {
	paths := map[string]string{}
	type aud struct {
		mode    string
		enabled bool
	}
	auds := map[string]aud{}
	// The audience rows are an upsert; failing to create them must not hide content URLs.
	if oid, err := s.orgUUID(ctx); err == nil {
		_, _ = s.DB.Exec(ctx, `insert into flutics.app_audience(app_id, org_id) select id, $2 from flutics.apps where workspace_id = $1 and kind = 'app' on conflict do nothing`, wsID, oid)
	}
	if rows, err := s.DB.Query(ctx, `select a.id::text, a.content_path, au.mode, au.public_enabled from flutics.apps a
		left join flutics.app_audience au on au.app_id = a.id where a.workspace_id = $1 and a.kind = 'app'`, wsID); err == nil {
		for rows.Next() {
			var id, cp string
			var mode *string
			var en *bool
			if rows.Scan(&id, &cp, &mode, &en) == nil {
				paths[id] = cp
				if mode != nil && en != nil {
					auds[id] = aud{*mode, *en}
				}
			}
		}
		rows.Close()
	}
	for _, a := range apps {
		if a.Kind != "app" {
			continue
		}
		a.URL = s.ShellAppURL(ctx, a.WorkspaceSlug, a.Slug)
		cp, ok := paths[a.ID]
		if !ok {
			continue
		}
		a.ContentURL = s.ContentOrigin(ctx) + cp + "/"
		if au, ok := auds[a.ID]; ok && a.publicAccess && au.mode == AudiencePublic && au.enabled {
			a.PublicLink = approute.PublicShellURL(s.PublicShellOrigin(ctx), a.WorkspaceSlug, a.Slug)
		}
	}
}
