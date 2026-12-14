package server

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/marketplace"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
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
	return c.OK(res)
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
	oid, ok := org.FromContext(c.R.Context())
	if !ok {
		return &core.Error{Status: 500, Msg: "org context missing"}
	}
	installed, err := s.marketplaceInstalled(c.R.Context(), oid, detail.Slug)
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
	out := map[string]any{
		"listing":          detail,
		"installed":        installed,
		"update_available": update,
	}
	return c.OK(out)
}

func (s *Server) marketplaceInstalled(ctx context.Context, oid org.ID, appSlug string) ([]marketplaceInstallRow, error) {
	rows, err := s.Svc.DB.Query(ctx, `select w.slug, coalesce(av.version, '')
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
		if err := rows.Scan(&r.Workspace, &r.Version); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Server) marketplaceInstall(c *Ctx) error {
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
	res, err := s.Svc.Publish(ctx, core.PublishInput{
		WorkspaceID: wsID, ManifestYAML: bundle.Manifest, Bundle: bundle.Bundle,
		ActorID: c.P.UserID, Perms: perms, Trigger: "marketplace",
	})
	if err == nil {
		s.InvalidateAgentTools()
	}
	return publishResponse(c, res, err)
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
