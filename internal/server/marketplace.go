package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/marketplace"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// marketplaceCatalog is the public catalog (real client or test fake).
type marketplaceCatalog interface {
	ListListings(ctx context.Context, q url.Values) (marketplace.ListingsResult, error)
	GetListing(ctx context.Context, publisher, slug string) (marketplace.ListingDetail, error)
	DownloadBundle(ctx context.Context, publisher, slug, version string) (marketplace.Bundle, error)
	Keys() *marketplace.KeySet
}

type marketplaceClient struct {
	*marketplace.Client
}

func (c *marketplaceClient) Keys() *marketplace.KeySet { return c.Client.Keys }

func (s *Server) marketplaceCatalog() (marketplaceCatalog, error) {
	if s.mpFake != nil {
		return s.mpFake, nil
	}
	s.mpOnce.Do(func() {
		base := strings.TrimSpace(s.Svc.Cfg.MarketplaceURL)
		c, err := marketplace.NewClient(base)
		if err != nil {
			s.mpInitErr = err
			return
		}
		s.mpClient = &marketplaceClient{Client: c}
	})
	if s.mpInitErr != nil {
		return nil, s.mpInitErr
	}
	if s.mpClient == nil {
		return nil, errors.New("marketplace client unavailable")
	}
	return s.mpClient, nil
}

func (s *Server) extendHTTPDeadlines(c *Ctx) {
	if dl := s.Svc.Cfg.HTTPWriteTimeout; dl > 0 {
		rc := http.NewResponseController(c.W)
		until := time.Now().Add(dl)
		_ = rc.SetReadDeadline(until)
		_ = rc.SetWriteDeadline(until)
	}
}

func (s *Server) marketplaceListings(c *Ctx) error {
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return &core.Error{Status: 503, Msg: "marketplace is not configured"}
	}
	q := url.Values{}
	for _, k := range []string{"q", "category", "official", "cursor", "limit"} {
		if v := c.R.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	res, err := cat.ListListings(c.R.Context(), q)
	if err != nil {
		return marketplaceUpstream(err)
	}
	oid, ok := org.FromContext(c.R.Context())
	if ok {
		if err := s.annotateMarketplaceListings(c.R.Context(), oid, &res); err != nil {
			return err
		}
	}
	return c.OK(res)
}

func mpListingCardKey(publisher, slug string) string { return publisher + "\x00" + slug }

func appMatchesMarketplaceListing(appSlug, mpPub, mpListing, cardPublisher, cardSlug string) bool {
	if mpPub != "" {
		return mpPub == cardPublisher && mpListing == cardSlug
	}
	return appSlug == cardSlug
}

func (s *Server) annotateMarketplaceListings(ctx context.Context, oid org.ID, res *marketplace.ListingsResult) error {
	for i := range res.Listings {
		res.Listings[i].Installed = false
		res.Listings[i].UpdateAvailable = false
		res.Listings[i].UpdateCount = 0
	}
	latestByCard := make(map[string]string)
	slugSet := make(map[string]struct{})
	for i := range res.Listings {
		card := &res.Listings[i]
		if card.Kind == "bundle" || card.Slug == "" {
			continue
		}
		latestByCard[mpListingCardKey(card.Publisher, card.Slug)] = card.LatestVersion
		slugSet[card.Slug] = struct{}{}
	}
	if len(latestByCard) > 0 {
		slugs := make([]string, 0, len(slugSet))
		for slug := range slugSet {
			slugs = append(slugs, slug)
		}
		flags, err := s.marketplaceListingInstallFlags(ctx, oid, slugs, latestByCard)
		if err != nil {
			return err
		}
		for i := range res.Listings {
			card := &res.Listings[i]
			if card.Kind == "bundle" {
				continue
			}
			st := flags[mpListingCardKey(card.Publisher, card.Slug)]
			card.Installed = st.Installed
			card.UpdateAvailable = st.UpdateAvailable
		}
	}
	memberRows := map[string][]marketplaceInstallRow{} // members repeat across bundles: query each once
	for i := range res.Listings {
		card := &res.Listings[i]
		if card.Kind != "bundle" {
			continue
		}
		var installed bool
		var updateCount int
		for _, m := range card.Apps {
			key := mpListingCardKey(m.Publisher, m.Slug)
			rows, ok := memberRows[key]
			if !ok {
				var err error
				if rows, err = s.marketplaceInstalled(ctx, oid, m.Publisher, m.Slug, true); err != nil {
					return err
				}
				memberRows[key] = rows
			}
			if len(rows) > 0 {
				installed = true
			}
			if m.Version == "" {
				continue
			}
			outdated := false
			for _, row := range rows {
				if semverLessMP(row.Version, m.Version) {
					outdated = true
					break
				}
			}
			if outdated {
				updateCount++
			}
		}
		card.Installed = installed
		card.UpdateCount = updateCount
		card.UpdateAvailable = updateCount > 0
	}
	return nil
}

type mpListingInstallFlags struct {
	Installed       bool
	UpdateAvailable bool
}

func (s *Server) marketplaceListingInstallFlags(ctx context.Context, oid org.ID, slugs []string, latestByCard map[string]string) (map[string]mpListingInstallFlags, error) {
	out := make(map[string]mpListingInstallFlags, len(latestByCard))
	for key := range latestByCard {
		out[key] = mpListingInstallFlags{}
	}
	rows, err := s.Svc.DB.Query(ctx, `select a.slug, coalesce(av.version, ''),
			coalesce(a.marketplace_publisher, ''), coalesce(a.marketplace_listing, '')
		from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id and w.org_id = $2
		left join flutics.app_versions av on av.id = a.current_version_id
		where a.kind = 'app' and a.slug = any($1)`, slugs, oid.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var slug, ver, mpPub, mpListing string
		if err := rows.Scan(&slug, &ver, &mpPub, &mpListing); err != nil {
			return nil, err
		}
		for key, latest := range latestByCard {
			pub, cardSlug, _ := strings.Cut(key, "\x00")
			if !appMatchesMarketplaceListing(slug, mpPub, mpListing, pub, cardSlug) {
				continue
			}
			st := out[key]
			st.Installed = true
			if latest != "" && semverLessMP(ver, latest) {
				st.UpdateAvailable = true
			}
			out[key] = st
		}
	}
	return out, rows.Err()
}

type marketplaceInstallRow struct {
	Workspace string `json:"workspace"`
	Version   string `json:"version"`
}

func (s *Server) marketplaceListingDetail(c *Ctx) error {
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return &core.Error{Status: 503, Msg: "marketplace is not configured"}
	}
	pub := c.Param("publisher")
	slug := c.Param("slug")
	detail, err := cat.GetListing(c.R.Context(), pub, slug)
	if err != nil {
		return marketplaceUpstream(err)
	}
	out := map[string]any{"listing": detail}
	if detail.Kind == "bundle" {
		oid, ok := org.FromContext(c.R.Context())
		if ok {
			installed, err := s.marketplaceBundleInstalled(c.R.Context(), oid, detail)
			if err != nil {
				return err
			}
			out["bundle_installed"] = installed
		}
		return c.OK(out)
	}
	oid, ok := org.FromContext(c.R.Context())
	if !ok {
		return &core.Error{Status: 500, Msg: "org context missing"}
	}
	installed, err := s.marketplaceInstalled(c.R.Context(), oid, pub, detail.Slug, false)
	if err != nil {
		return err
	}
	latest := ""
	if len(detail.Versions) > 0 {
		latest = detail.Versions[0].Version
	}
	update := false
	for _, row := range installed {
		if latest != "" && semverLessMP(row.Version, latest) {
			update = true
			break
		}
	}
	out["installed"] = installed
	out["update_available"] = update
	return c.OK(out)
}

// strict keeps only apps whose current version came from the marketplace (same rule as
// auto-update): bundle uninstall deletes by slug, so a hand-published or hand-republished app
// sharing a member's slug must never be listed.
func (s *Server) marketplaceInstalled(ctx context.Context, oid org.ID, cardPublisher, appSlug string, strict bool) ([]marketplaceInstallRow, error) {
	rows, err := s.Svc.DB.Query(ctx, `select w.slug, coalesce(av.version, ''),
			coalesce(a.marketplace_publisher, ''), coalesce(a.marketplace_listing, ''), a.slug, coalesce(av.trigger, '')
		from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id and w.org_id = $2
		left join flutics.app_versions av on av.id = a.current_version_id
		where a.slug = $1 and a.kind = 'app'`, appSlug, oid.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []marketplaceInstallRow
	for rows.Next() {
		var r marketplaceInstallRow
		var mpPub, mpListing, slug, trigger string
		if err := rows.Scan(&r.Workspace, &r.Version, &mpPub, &mpListing, &slug, &trigger); err != nil {
			return nil, err
		}
		if strict && trigger != "marketplace" || !appMatchesMarketplaceListing(slug, mpPub, mpListing, cardPublisher, appSlug) {
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type bundleInstalledApp struct {
	Publisher string `json:"publisher"`
	Slug      string `json:"slug"`
	Version   string `json:"version"`
}

type bundleInstalledRow struct {
	Workspace string               `json:"workspace"`
	Apps      []bundleInstalledApp `json:"apps"`
}

func bundleMemberUnion(detail marketplace.ListingDetail) []marketplace.BundleMember {
	seen := make(map[string]struct{})
	var out []marketplace.BundleMember
	for _, ver := range detail.Versions {
		for _, m := range ver.Apps {
			key := m.Publisher + "\x00" + m.Slug
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, m)
		}
	}
	return out
}

func (s *Server) marketplaceBundleInstalled(ctx context.Context, oid org.ID, detail marketplace.ListingDetail) ([]bundleInstalledRow, error) {
	members := bundleMemberUnion(detail)
	if len(members) == 0 {
		return nil, nil
	}
	byWS := make(map[string][]bundleInstalledApp)
	for _, m := range members {
		rows, err := s.marketplaceInstalled(ctx, oid, m.Publisher, m.Slug, true)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			byWS[row.Workspace] = append(byWS[row.Workspace], bundleInstalledApp{
				Publisher: m.Publisher,
				Slug:      m.Slug,
				Version:   row.Version,
			})
		}
	}
	out := make([]bundleInstalledRow, 0, len(byWS))
	for ws, apps := range byWS {
		out = append(out, bundleInstalledRow{Workspace: ws, Apps: apps})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Workspace < out[j].Workspace })
	return out, nil
}

func (s *Server) workspaceAppVersion(ctx context.Context, wsID, slug string) (version string, installed bool, err error) {
	err = s.Svc.DB.QueryRow(ctx, `select coalesce(av.version, '') from flutics.apps a
		left join flutics.app_versions av on av.id = a.current_version_id
		where a.workspace_id = $1 and a.slug = $2 and a.kind = 'app'`, wsID, slug).Scan(&version)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	return version, true, nil
}

type bundleInstallAppRow struct {
	Publisher string `json:"publisher"`
	Slug      string `json:"slug"`
	Version   string `json:"version"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
}

func marketplaceSafeErr(err error) string {
	if err == nil {
		return ""
	}
	if e, ok := core.AsError(err); ok {
		return e.Msg
	}
	return "install failed"
}

func publishApplied(res *core.PublishResult, err error) bool {
	return err == nil && res != nil && res.Applied
}

func (s *Server) marketplaceInstall(c *Ctx) error {
	s.extendHTTPDeadlines(c)
	var in struct {
		Publisher string `json:"publisher"`
		Slug      string `json:"slug"`
		Version   string `json:"version"`
		Workspace string `json:"workspace"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	in.Publisher = strings.TrimSpace(in.Publisher)
	in.Slug = strings.TrimSpace(in.Slug)
	in.Workspace = strings.TrimSpace(in.Workspace)
	in.Version = strings.TrimSpace(in.Version)
	if in.Publisher == "" || in.Slug == "" || in.Workspace == "" {
		return &core.Error{Status: 400, Msg: "publisher, slug and workspace are required"}
	}
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return &core.Error{Status: 503, Msg: "marketplace is not configured"}
	}
	ctx := c.R.Context()
	oid, ok := org.FromContext(ctx)
	if !ok {
		return &core.Error{Status: 500, Msg: "org context missing"}
	}
	var wsID string
	if err := s.Svc.DB.QueryRow(ctx, `select id from flutics.workspaces where slug = $1 and org_id = $2`,
		in.Workspace, oid.String()).Scan(&wsID); err != nil {
		return core.ErrNotFound
	}
	perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, wsID)
	if err != nil {
		return err
	}
	if !perms.Has(rbac.AppsCreate) && !perms.Has(rbac.AppsUpdate) {
		return &core.Error{Status: 403, Msg: "you need apps:create or apps:update on the target workspace"}
	}
	detail, err := cat.GetListing(ctx, in.Publisher, in.Slug)
	if err != nil {
		return marketplaceUpstream(err)
	}
	if detail.PriceCents != nil && *detail.PriceCents > 0 {
		return &core.Error{Status: 422, Msg: "paid marketplace listings are not supported on this cell"}
	}
	ver := in.Version
	if ver == "" {
		if len(detail.Versions) == 0 {
			return &core.Error{Status: 404, Msg: "no installable version"}
		}
		ver = detail.Versions[0].Version
	}
	bundle, err := cat.DownloadBundle(ctx, in.Publisher, in.Slug, ver)
	if err != nil {
		return marketplaceUpstream(err)
	}
	if err := marketplace.VerifyBundle(ctx, cat.Keys(), bundle); err != nil {
		switch {
		case errors.Is(err, marketplace.ErrUnknownKey), errors.Is(err, marketplace.ErrBadSignature), errors.Is(err, marketplace.ErrSHA256Mismatch), errors.Is(err, marketplace.ErrBadBundleB64):
			return &core.Error{Status: 422, Msg: err.Error()}
		default:
			return marketplaceUpstream(err)
		}
	}

	if marketplace.ManifestKind(bundle.Manifest) == "bundle" {
		bm, err := marketplace.ParseBundleManifest(bundle.Manifest)
		if err != nil {
			return &core.Error{Status: 422, Msg: err.Error()}
		}
		if bm.Slug != in.Slug || bm.Version != ver {
			return &core.Error{Status: 422, Msg: "bundle manifest does not match listing reference"}
		}
		return s.marketplaceInstallBundle(c, cat, wsID, perms, bm, map[string]any{
			"publisher": in.Publisher, "listing": in.Slug, "version": ver,
		})
	}

	auditMeta := map[string]any{"publisher": in.Publisher, "listing": in.Slug, "version": ver}
	groupsCreated, err := s.marketplacePrepareDeclaredGroups(c, cat, bundle.Manifest, nil, auditMeta)
	if err != nil {
		return err
	}
	res, err := s.Svc.Publish(ctx, core.PublishInput{
		WorkspaceID: wsID, ManifestYAML: bundle.Manifest, Bundle: bundle.Bundle,
		ActorID: c.P.UserID, Perms: perms, Trigger: "marketplace", MarketplaceVerified: true,
		Marketplace: &core.MarketplaceSource{Publisher: in.Publisher, Listing: in.Slug, Version: ver},
	})
	if publishApplied(res, err) {
		s.InvalidateAgentTools()
	}
	return marketplaceInstallJSON(c, res, err, groupsCreated)
}

func (s *Server) marketplaceInstallBundle(c *Ctx, cat marketplaceCatalog, wsID string, perms rbac.Set, bm *marketplace.BundleManifest, auditMeta map[string]any) error {
	ctx := c.R.Context()
	groupsCreated, err := s.marketplacePrepareDeclaredGroups(c, cat, nil, bm, auditMeta)
	if err != nil {
		return err
	}
	rows := make([]bundleInstallAppRow, len(bm.Apps))
	for i, ref := range bm.Apps {
		rows[i] = bundleInstallAppRow{Publisher: ref.Publisher, Slug: ref.Slug, Version: ref.Version, Status: "not_run"}
	}
	ok := true
	anyInstalled := false
	stopped := false
	for i, ref := range bm.Apps {
		if stopped {
			break
		}
		if cur, have, err := s.workspaceAppVersion(ctx, wsID, ref.Slug); err != nil {
			rows[i].Status = "failed"
			rows[i].Error = "install failed"
			ok, stopped = false, true
			continue
		} else if have && cur == ref.Version {
			rows[i].Status = "skipped"
			s.backfillMarketplaceSource(ctx, wsID, ref, c.P.UserID)
			continue
		}
		md, err := cat.GetListing(ctx, ref.Publisher, ref.Slug)
		if err != nil {
			rows[i].Status = "failed"
			rows[i].Error = marketplaceSafeErr(marketplaceUpstream(err))
			ok, stopped = false, true
			continue
		}
		if md.PriceCents != nil && *md.PriceCents > 0 {
			rows[i].Status = "failed"
			rows[i].Error = "paid marketplace listings are not supported on this cell"
			ok, stopped = false, true
			continue
		}
		mb, err := s.marketplaceFetchVerified(ctx, cat, ref.Publisher, ref.Slug, ref.Version)
		if err != nil {
			rows[i].Status = "failed"
			switch {
			case errors.Is(err, marketplace.ErrUnknownKey), errors.Is(err, marketplace.ErrBadSignature), errors.Is(err, marketplace.ErrSHA256Mismatch), errors.Is(err, marketplace.ErrBadBundleB64):
				rows[i].Error = err.Error()
			default:
				rows[i].Error = marketplaceSafeErr(marketplaceUpstream(err))
			}
			ok, stopped = false, true
			continue
		}
		m, err := manifest.Parse(mb.Manifest)
		if err != nil {
			rows[i].Status = "failed"
			rows[i].Error = "invalid app manifest"
			ok, stopped = false, true
			continue
		}
		if m.Slug != ref.Slug || m.Version != ref.Version {
			rows[i].Status = "failed"
			rows[i].Error = "app manifest does not match listing reference"
			ok, stopped = false, true
			continue
		}
		if err := s.marketplaceEnsureMemberGroups(c, m.Groups, auditMeta); err != nil {
			rows[i].Status = "failed"
			rows[i].Error = marketplaceSafeErr(err)
			ok, stopped = false, true
			continue
		}
		res, err := s.Svc.Publish(ctx, core.PublishInput{
			WorkspaceID: wsID, ManifestYAML: mb.Manifest, Bundle: mb.Bundle,
			ActorID: c.P.UserID, Perms: perms, Trigger: "marketplace", MarketplaceVerified: true,
			Marketplace: &core.MarketplaceSource{Publisher: ref.Publisher, Listing: ref.Slug, Version: ref.Version},
		})
		if !publishApplied(res, err) {
			rows[i].Status = "failed"
			rows[i].Error = marketplaceSafeErr(err)
			if rows[i].Error == "" {
				rows[i].Error = "install failed"
			}
			ok, stopped = false, true
			continue
		}
		rows[i].Status = "installed"
		if res.Version != ref.Version {
			// Publish bumps a version number the app has used before.
			rows[i].Error = "installed as " + res.Version
		}
		anyInstalled = true
	}
	if anyInstalled {
		s.InvalidateAgentTools()
	}
	out := map[string]any{"kind": "bundle", "ok": ok, "apps": rows}
	if len(groupsCreated) > 0 {
		out["groups_created"] = groupsCreated
	}
	return c.JSON(200, out)
}

func marketplaceUpstream(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "HTTP 404") {
		return core.ErrNotFound
	}
	return &core.Error{Status: 502, Msg: "could not reach the marketplace"}
}

func semverLessMP(a, b string) bool {
	pa, pb := semverPartsMP(a), semverPartsMP(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func semverPartsMP(v string) [3]int {
	var p [3]int
	fmt.Sscanf(v, "%d.%d.%d", &p[0], &p[1], &p[2])
	return p
}
