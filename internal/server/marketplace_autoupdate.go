package server

import (
	"context"
	"errors"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/marketplace"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

func validGlobalAutoUpdate(v string) bool { return v == "on" || v == "off" }
func validScopedAutoUpdate(v string) bool { return v == "inherit" || v == "on" || v == "off" }

func (s *Server) orgMarketplaceAutoUpdate(ctx context.Context, oid org.ID) (string, error) {
	var v string
	err := s.Svc.DB.QueryRow(ctx, `select marketplace_auto_update from flutics.orgs where id = $1`, oid.String()).Scan(&v)
	return v, err
}

func (s *Server) setOrgMarketplaceAutoUpdate(ctx context.Context, oid org.ID, value string) error {
	tag, err := s.Svc.DB.Exec(ctx, `update flutics.orgs set marketplace_auto_update = $2 where id = $1`, oid.String(), value)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.ErrNotFound
	}
	return nil
}

func (s *Server) getAdminMarketplaceAutoUpdate(c *Ctx) error {
	oid, err := s.Svc.OrgUUID(c.R.Context())
	if err != nil {
		return err
	}
	v, err := s.orgMarketplaceAutoUpdate(c.R.Context(), org.ID(oid))
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"value": v, "effective": v})
}

func (s *Server) putAdminMarketplaceAutoUpdate(c *Ctx) error {
	var in struct {
		Value string `json:"value"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !validGlobalAutoUpdate(in.Value) {
		return &core.Error{Status: 400, Msg: "value must be on or off"}
	}
	oid, err := s.Svc.OrgUUID(c.R.Context())
	if err != nil {
		return err
	}
	if err := s.setOrgMarketplaceAutoUpdate(c.R.Context(), org.ID(oid), in.Value); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "instance.marketplace_auto_update.update", in.Value, nil)
	return c.OK(map[string]any{"value": in.Value, "effective": in.Value})
}

func (s *Server) getWorkspaceMarketplaceAutoUpdate(c *Ctx) error {
	var wsVal string
	var orgVal string
	err := s.Svc.DB.QueryRow(c.R.Context(), `select w.marketplace_auto_update, o.marketplace_auto_update
		from flutics.workspaces w join flutics.orgs o on o.id = w.org_id where w.id = $1`, c.WS.ID).
		Scan(&wsVal, &orgVal)
	if err != nil {
		return err
	}
	eff, src := core.ResolveMarketplaceAutoUpdate("inherit", wsVal, orgVal)
	return c.OK(map[string]any{"value": wsVal, "global": orgVal, "effective": eff, "source": src})
}

func (s *Server) putWorkspaceMarketplaceAutoUpdate(c *Ctx) error {
	var in struct {
		Value string `json:"value"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !validScopedAutoUpdate(in.Value) {
		return &core.Error{Status: 400, Msg: "value must be inherit, on, or off"}
	}
	tag, err := s.Svc.DB.Exec(c.R.Context(), `update flutics.workspaces set marketplace_auto_update = $2 where id = $1`, c.WS.ID, in.Value)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.ErrNotFound
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "workspace.marketplace_auto_update.update", c.WS.Slug, map[string]any{"value": in.Value})
	return s.getWorkspaceMarketplaceAutoUpdate(c)
}

type appAutoUpdateRow struct {
	appVal, wsVal, orgVal string
	publisher             *string
	trigger               string
	mpVersion             *string
}

func (s *Server) loadAppAutoUpdate(ctx context.Context, wsID, slug string) (appAutoUpdateRow, error) {
	var r appAutoUpdateRow
	err := s.Svc.DB.QueryRow(ctx, `select a.marketplace_auto_update, w.marketplace_auto_update, o.marketplace_auto_update,
		a.marketplace_publisher, coalesce(av.trigger, ''), a.marketplace_version
		from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id
		join flutics.orgs o on o.id = w.org_id
		left join flutics.app_versions av on av.id = a.current_version_id
		where a.workspace_id = $1 and a.slug = $2`, wsID, slug).
		Scan(&r.appVal, &r.wsVal, &r.orgVal, &r.publisher, &r.trigger, &r.mpVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, core.ErrNotFound
	}
	return r, err
}

func (s *Server) getAppMarketplaceAutoUpdate(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	r, err := s.loadAppAutoUpdate(c.R.Context(), c.WS.ID, a.Slug)
	if err != nil {
		return err
	}
	mp := r.publisher != nil && *r.publisher != "" && r.trigger == "marketplace"
	eff, src := core.ResolveMarketplaceAutoUpdate(r.appVal, r.wsVal, r.orgVal)
	ver := ""
	if r.mpVersion != nil {
		ver = *r.mpVersion
	}
	return c.OK(map[string]any{
		"marketplace": mp, "value": r.appVal, "workspace": r.wsVal, "global": r.orgVal,
		"effective": eff, "source": src, "version": ver,
	})
}

func (s *Server) putAppMarketplaceAutoUpdate(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	var in struct {
		Value string `json:"value"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !validScopedAutoUpdate(in.Value) {
		return &core.Error{Status: 400, Msg: "value must be inherit, on, or off"}
	}
	tag, err := s.Svc.DB.Exec(c.R.Context(), `update flutics.apps set marketplace_auto_update = $3 where workspace_id = $1 and slug = $2`,
		c.WS.ID, a.Slug, in.Value)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.ErrNotFound
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "app.marketplace_auto_update.update", a.Slug, map[string]any{"value": in.Value})
	return s.getAppMarketplaceAutoUpdate(c)
}

func (s *Server) marketplaceFetchVerified(ctx context.Context, cat marketplaceCatalog, publisher, listing, version string) (marketplace.Bundle, error) {
	bundle, err := cat.DownloadBundle(ctx, publisher, listing, version)
	if err != nil {
		return marketplace.Bundle{}, err
	}
	if err := marketplace.VerifyBundle(ctx, cat.Keys(), bundle); err != nil {
		return marketplace.Bundle{}, err
	}
	return bundle, nil
}

type marketplaceAutoUpdateCand struct {
	id, versionID, wsID, slug, pub, listing, mpVer, installedBy string
	appVal, wsVal, orgVal                                       string
}

// backfillMarketplaceSource tracks a marketplace install that predates provenance.
func (s *Server) backfillMarketplaceSource(ctx context.Context, wsID string, ref marketplace.AppRef, userID string) {
	if _, err := s.Svc.DB.Exec(ctx, `update flutics.apps a set marketplace_publisher = $3, marketplace_listing = $2, marketplace_version = $4,
		marketplace_installed_by = $5 from flutics.app_versions av
		where a.workspace_id = $1 and a.slug = $2 and a.marketplace_publisher is null
		and av.id = a.current_version_id and av.trigger = 'marketplace'`, wsID, ref.Slug, ref.Publisher, ref.Version, userID); err != nil {
		s.log.ErrorContext(ctx, "marketplace provenance", "err", err, "slug", ref.Slug, "workspace_id", wsID)
	}
}

// MarketplaceAutoUpdate polls the public catalog and publishes non-destructive updates.
func (s *Server) MarketplaceAutoUpdate(ctx context.Context) error {
	if s.Svc.Cfg.MarketplaceURL == "" {
		return nil
	}
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return err
	}
	ctx = core.WithRequestMeta(org.WithSystem(ctx), core.RequestMeta{ActorKind: "service"})
	return s.Svc.EachOrg(ctx, func(ctx context.Context) error {
		rows, err := s.Svc.DB.Query(ctx, `select a.id, a.current_version_id::text, a.workspace_id, a.slug, a.marketplace_publisher, coalesce(a.marketplace_listing, ''),
			coalesce(a.marketplace_version, ''), coalesce(a.marketplace_installed_by::text, ''),
			a.marketplace_auto_update, w.marketplace_auto_update, o.marketplace_auto_update
			from flutics.apps a
			join flutics.workspaces w on w.id = a.workspace_id
			join flutics.orgs o on o.id = w.org_id
			join flutics.app_versions av on av.id = a.current_version_id
			where a.marketplace_publisher is not null and av.trigger = 'marketplace'`)
		if err != nil {
			return err
		}
		var cands []marketplaceAutoUpdateCand
		for rows.Next() {
			var c marketplaceAutoUpdateCand
			if err := rows.Scan(&c.id, &c.versionID, &c.wsID, &c.slug, &c.pub, &c.listing, &c.mpVer, &c.installedBy, &c.appVal, &c.wsVal, &c.orgVal); err != nil {
				rows.Close()
				return err
			}
			if eff, _ := core.ResolveMarketplaceAutoUpdate(c.appVal, c.wsVal, c.orgVal); eff != "on" {
				continue
			}
			cands = append(cands, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range cands {
			s.pollMarketplaceApp(ctx, cat, c)
		}
		return nil
	})
}

func (s *Server) pollMarketplaceApp(ctx context.Context, cat marketplaceCatalog, c marketplaceAutoUpdateCand) {
	detail, err := cat.GetListing(ctx, c.pub, c.listing)
	if err != nil {
		s.log.WarnContext(ctx, "marketplace auto-update listing", "app", c.slug, "err", err)
		return
	}
	if detail.PriceCents != nil && *detail.PriceCents > 0 {
		return
	}
	if len(detail.Versions) == 0 {
		return
	}
	latest := detail.Versions[0].Version
	if !semverLessMP(c.mpVer, latest) {
		return
	}
	bundle, err := s.marketplaceFetchVerified(ctx, cat, c.pub, c.listing, latest)
	var m *manifest.Manifest
	if err == nil {
		m, err = manifest.Parse(bundle.Manifest)
	}
	if err != nil {
		s.log.WarnContext(ctx, "marketplace auto-update fetch", "app", c.slug, "err", err)
		return
	}
	if m.Slug != c.slug || m.Version != latest {
		s.log.WarnContext(ctx, "marketplace auto-update manifest mismatch", "app", c.slug, "want_slug", c.slug, "want_version", latest, "got_slug", m.Slug, "got_version", m.Version)
		return
	}
	if c.installedBy == "" {
		s.log.WarnContext(ctx, "marketplace auto-update missing installer", "app", c.slug, "workspace_id", c.wsID)
		return
	}
	perms, err := rbac.Effective(ctx, s.Svc.DB, c.installedBy, c.wsID)
	if err != nil {
		s.log.WarnContext(ctx, "marketplace auto-update perms", "app", c.slug, "err", err)
		return
	}
	if !perms.Has(rbac.AppsUpdate) && !perms.Has(rbac.AppsCreate) {
		s.log.WarnContext(ctx, "marketplace auto-update installer lacks apps:update", "app", c.slug, "user", c.installedBy)
		return
	}
	// The catalog calls take a while: the setting may have been turned off meanwhile.
	now, err := s.loadAppAutoUpdate(ctx, c.wsID, c.slug)
	if err != nil {
		s.log.WarnContext(ctx, "marketplace auto-update recheck", "app", c.slug, "err", err)
		return
	}
	if eff, _ := core.ResolveMarketplaceAutoUpdate(now.appVal, now.wsVal, now.orgVal); eff != "on" {
		return
	}
	res, err := s.Svc.Publish(ctx, core.PublishInput{
		WorkspaceID: c.wsID, ManifestYAML: bundle.Manifest, Bundle: bundle.Bundle,
		ActorID: c.installedBy, Perms: perms, Trigger: "marketplace", ExpectVersionID: c.versionID,
		MarketplaceVerified: true,
		Marketplace:         &core.MarketplaceSource{Publisher: c.pub, Listing: c.listing, Version: latest},
	})
	if err != nil {
		if e, ok := core.AsError(err); ok && e.Status == 409 && res != nil && res.Plan != nil && res.Plan.Destructive {
			s.log.WarnContext(ctx, "marketplace auto-update skipped destructive plan",
				"app", c.slug, "workspace_id", c.wsID, "from", c.mpVer, "to", latest,
				"detail", "publish with --force required")
			return
		}
		s.log.WarnContext(ctx, "marketplace auto-update publish", "app", c.slug, "err", err)
		return
	}
	if !publishApplied(res, err) {
		return
	}
	s.InvalidateAgentTools()
	s.log.InfoContext(ctx, "marketplace auto-update applied", "app", c.slug, "workspace_id", c.wsID, "version", latest)
}
