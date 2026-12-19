package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/marketplace"
	"github.com/flutics/flutics/internal/rbac"
)

type marketplaceGroupPreview struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Exists      bool   `json:"exists"`
}

func (s *Server) orgGroupSlugExists(ctx context.Context) (map[string]bool, error) {
	gs, err := s.Svc.ListOrgGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(gs)*2)
	for _, g := range gs {
		out[strings.ToLower(strings.TrimSpace(g.Slug))] = true
		out[strings.ToLower(strings.TrimSpace(g.Name))] = true
	}
	return out, nil
}

func declaredOrgGroupExists(name string, have map[string]bool) bool {
	name = strings.TrimSpace(name)
	if have[strings.ToLower(name)] {
		return true
	}
	if have[manifest.DeclaredGroupSlug(name)] {
		return true
	}
	return false
}

func marketplaceMissingGroupNames(decls []manifest.GroupDecl, have map[string]bool) []string {
	var names []string
	for _, d := range decls {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		if !declaredOrgGroupExists(name, have) {
			names = append(names, name)
		}
	}
	return names
}

func marketplaceGroupPreviews(decls []manifest.GroupDecl, have map[string]bool) []marketplaceGroupPreview {
	out := make([]marketplaceGroupPreview, 0, len(decls))
	for _, d := range decls {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		out = append(out, marketplaceGroupPreview{
			Name:        name,
			Description: strings.TrimSpace(d.Description),
			Exists:      declaredOrgGroupExists(name, have),
		})
	}
	return out
}

func (s *Server) marketplaceCollectDeclaredGroups(ctx context.Context, cat marketplaceCatalog, bundle []byte, bm *marketplace.BundleManifest) ([]manifest.GroupDecl, error) {
	if bm != nil {
		parts := [][]manifest.GroupDecl{bm.Groups}
		for _, ref := range bm.Apps {
			mb, err := s.marketplaceFetchVerified(ctx, cat, ref.Publisher, ref.Slug, ref.Version)
			if err != nil {
				// The install loop reports this member's failure per app; it has no groups to create.
				continue
			}
			m, err := manifest.Parse(mb.Manifest)
			if err != nil || m.Slug != ref.Slug || m.Version != ref.Version ||
				len(manifest.ValidateDeclaredGroups("groups", m.Groups)) > 0 {
				continue // the install loop fails this member; never create groups for a manifest Publish would reject
			}
			parts = append(parts, m.Groups)
		}
		return manifest.MergeDeclaredGroups(parts...), nil
	}
	m, err := manifest.Parse(bundle)
	if err != nil {
		return nil, &core.Error{Status: 422, Msg: err.Error()}
	}
	if err := manifest.DeclaredGroupsError(manifest.ValidateDeclaredGroups("groups", m.Groups)); err != nil {
		return nil, &core.Error{Status: 422, Msg: err.Error()}
	}
	return manifest.MergeDeclaredGroups(m.Groups), nil
}

func (s *Server) marketplacePrepareDeclaredGroups(c *Ctx, cat marketplaceCatalog, manifestYAML []byte, bm *marketplace.BundleManifest, auditMeta map[string]any) ([]string, error) {
	ctx := c.R.Context()
	decls, err := s.marketplaceCollectDeclaredGroups(ctx, cat, manifestYAML, bm)
	if err != nil {
		return nil, err
	}
	if len(decls) == 0 {
		return nil, nil
	}
	have, err := s.orgGroupSlugExists(ctx)
	if err != nil {
		return nil, err
	}
	missing := marketplaceMissingGroupNames(decls, have)
	if len(missing) > 0 && !c.Perms.Has(rbac.GroupsCreate) {
		return nil, &core.Error{Status: 403, Msg: fmt.Sprintf("requires %s to create groups: %s", rbac.GroupsCreate, strings.Join(missing, ", "))}
	}
	res, err := s.Svc.EnsureOrgGroups(ctx, c.P.UserID, decls, auditMeta)
	if err != nil {
		return nil, err
	}
	return res.Created, nil
}

func marketplaceInstallJSON(c *Ctx, res *core.PublishResult, err error, groupsCreated []string) error {
	if err != nil {
		return publishResponse(c, res, err)
	}
	status := 200
	if res.Created {
		status = 201
	}
	if len(groupsCreated) == 0 {
		return c.JSON(status, res)
	}
	b, mErr := json.Marshal(res)
	if mErr != nil {
		return publishResponse(c, res, err)
	}
	var body map[string]any
	if json.Unmarshal(b, &body) != nil {
		return publishResponse(c, res, err)
	}
	body["groups_created"] = groupsCreated
	return c.JSON(status, body)
}

func (s *Server) marketplaceListingGroups(c *Ctx) error {
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return &core.Error{Status: 503, Msg: "marketplace is not configured"}
	}
	pub := c.Param("publisher")
	slug := c.Param("slug")
	ver := strings.TrimSpace(c.R.URL.Query().Get("version"))
	ctx := c.R.Context()
	detail, err := cat.GetListing(ctx, pub, slug)
	if err != nil {
		return marketplaceUpstream(err)
	}
	if ver == "" {
		if len(detail.Versions) == 0 {
			return &core.Error{Status: 404, Msg: "no installable version"}
		}
		ver = detail.Versions[0].Version
	}
	bundle, err := cat.DownloadBundle(ctx, pub, slug, ver)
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
	var bm *marketplace.BundleManifest
	if marketplace.ManifestKind(bundle.Manifest) == "bundle" {
		parsed, err := marketplace.ParseBundleManifest(bundle.Manifest)
		if err != nil {
			return &core.Error{Status: 422, Msg: err.Error()}
		}
		bm = parsed
	}
	decls, err := s.marketplaceCollectDeclaredGroups(ctx, cat, bundle.Manifest, bm)
	if err != nil {
		return err
	}
	have, err := s.orgGroupSlugExists(ctx)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"groups": marketplaceGroupPreviews(decls, have)})
}

// marketplaceEnsureMemberGroups creates a bundle member's declared groups right before it is
// published, so a member whose pre-check fetch failed still gets its groups (or fails clearly).
func (s *Server) marketplaceEnsureMemberGroups(c *Ctx, decls []manifest.GroupDecl, auditMeta map[string]any) error {
	if len(decls) == 0 || len(manifest.ValidateDeclaredGroups("groups", decls)) > 0 {
		return nil
	}
	ctx := c.R.Context()
	have, err := s.orgGroupSlugExists(ctx)
	if err != nil {
		return err
	}
	if missing := marketplaceMissingGroupNames(decls, have); len(missing) > 0 && !c.Perms.Has(rbac.GroupsCreate) {
		return &core.Error{Status: 403, Msg: fmt.Sprintf("requires %s to create groups: %s", rbac.GroupsCreate, strings.Join(missing, ", "))}
	}
	_, err = s.Svc.EnsureOrgGroups(ctx, c.P.UserID, decls, auditMeta)
	return err
}
