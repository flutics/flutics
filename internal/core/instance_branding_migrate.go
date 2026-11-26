package core

import (
	"context"
	"encoding/json"
	"strings"
)

// MigrateInstanceBrandingAssets copies legacy workspace-scoped logo/favicon objects to
// branding/instance/* and rewrites instance_settings branding keys (idempotent).
func (s *Service) MigrateInstanceBrandingAssets(ctx context.Context) error {
	b, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return err
	}
	next := b
	changed := false
	if k, c := s.migrateOneInstanceBrandingAsset(ctx, "logo", next.LogoKey); c {
		next.LogoKey = k
		changed = true
	}
	if k, c := s.migrateOneInstanceBrandingAsset(ctx, "favicon", next.FaviconKey); c {
		next.FaviconKey = k
		changed = true
	}
	if !changed {
		return nil
	}
	raw, _ := json.Marshal(normalizeInstanceBranding(next))
	oid, oerr := s.orgUUID(ctx)
	if oerr != nil {
		return oerr
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_by, updated_at, org_id) values ($1,$2,null,now(),$3)
		on conflict (key) do update set config = excluded.config, updated_at = now()`, SettingBranding, raw, oid)
	return err
}

func (s *Service) migrateOneInstanceBrandingAsset(ctx context.Context, kind, key string) (string, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false
	}
	if allowedInstanceBrandingStorageKey(key) {
		return key, false
	}
	legacyKind, ok := legacyWorkspaceBrandingStorageKey(key)
	if !ok {
		return "", false
	}
	if legacyKind != kind && !(legacyKind == "icon" && kind == "logo") {
		return "", false
	}
	data, err := s.Store.Get(ctx, key)
	if err != nil || len(data) == 0 {
		return "", false
	}
	newKey := instanceBrandingAssetKey(kind)
	ct := brandingContentType(newKey)
	if err := s.Store.Put(ctx, newKey, data, ct); err != nil {
		return key, false
	}
	return newKey, true
}

func legacyWorkspaceBrandingStorageKey(key string) (assetKind string, ok bool) {
	if key == "" || strings.Contains(key, "..") {
		return "", false
	}
	if !strings.HasPrefix(key, "branding/") {
		return "", false
	}
	rest := strings.TrimPrefix(key, "branding/")
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[1] == "" {
		return "", false
	}
	if !ValidUUID(parts[0]) {
		return "", false
	}
	switch parts[1] {
	case "logo", "favicon", "icon":
		return parts[1], true
	default:
		return "", false
	}
}

func brandingContentType(key string) string {
	switch {
	case strings.HasSuffix(key, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(key, ".ico"):
		return "image/x-icon"
	case strings.HasSuffix(key, ".jpg"), strings.HasSuffix(key, ".jpeg"):
		return "image/jpeg"
	default:
		return "image/png"
	}
}

// ResolveInstanceBrandingPublicURLs returns logo/favicon URLs only when the asset can be served.
func (s *Service) ResolveInstanceBrandingPublicURLs(ctx context.Context, b InstanceBranding) (logoURL, faviconURL string) {
	if u := strings.TrimSpace(b.LogoURL); u != "" && isHTTPURL(u) {
		logoURL = u
	} else if s.instanceBrandingAssetAvailable(ctx, "logo", b.LogoKey) {
		logoURL = "/api/v1/public/branding/logo"
	}
	if u := strings.TrimSpace(b.FaviconURL); u != "" && isHTTPURL(u) {
		faviconURL = u
	} else if s.instanceBrandingAssetAvailable(ctx, "favicon", b.FaviconKey) {
		faviconURL = "/api/v1/public/branding/favicon"
	}
	return logoURL, faviconURL
}

func (s *Service) instanceBrandingAssetAvailable(ctx context.Context, kind, key string) bool {
	key = strings.TrimSpace(key)
	if key == "" || !allowedInstanceBrandingStorageKey(key) {
		return false
	}
	b, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return false
	}
	stored := b.LogoKey
	if kind == "favicon" {
		stored = b.FaviconKey
	}
	if stored != key {
		return false
	}
	_, _, err = s.GetInstanceBrandingAsset(ctx, kind)
	return err == nil
}
