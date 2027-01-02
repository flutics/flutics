package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/flutics/flutics/internal/cluster"
)

const SettingBranding = "branding"

// InstanceBranding is company-level chrome (login, shell logo, emails, default app theme).
type InstanceBranding struct {
	CompanyName      string `json:"company_name,omitempty"`
	LogoURL          string `json:"logo_url,omitempty"`
	LogoKey          string `json:"logo_key,omitempty"`
	FaviconURL       string `json:"favicon_url,omitempty"`
	FaviconKey       string `json:"favicon_key,omitempty"`
	PrimaryColor     string `json:"primary_color,omitempty"`
	PrimaryColorDark string `json:"primary_color_dark,omitempty"`
}

func (b InstanceBranding) DisplayCompany() string {
	if strings.TrimSpace(b.CompanyName) != "" {
		return strings.TrimSpace(b.CompanyName)
	}
	return defaultBrandName
}

func (b InstanceBranding) ResolvedPrimary(dark bool) string {
	c := strings.TrimSpace(b.PrimaryColor)
	if dark {
		if c2 := strings.TrimSpace(b.PrimaryColorDark); c2 != "" {
			return expandHexColor(c2)
		}
		return defaultPrimaryDark
	}
	if c != "" {
		return normalizeLegacyPrimary(expandHexColor(c))
	}
	return defaultPrimaryLight
}

func instanceBrandingFromJSON(raw []byte) InstanceBranding {
	if len(raw) == 0 {
		return InstanceBranding{PrimaryColor: defaultPrimaryLight, PrimaryColorDark: defaultPrimaryDark}
	}
	var b InstanceBranding
	json.Unmarshal(raw, &b)
	return normalizeInstanceBranding(b)
}

func normalizeInstanceBranding(b InstanceBranding) InstanceBranding {
	b.CompanyName = strings.TrimSpace(b.CompanyName)
	b.LogoURL = strings.TrimSpace(b.LogoURL)
	b.FaviconURL = strings.TrimSpace(b.FaviconURL)
	b.PrimaryColor = strings.TrimSpace(b.PrimaryColor)
	b.PrimaryColorDark = strings.TrimSpace(b.PrimaryColorDark)
	if b.PrimaryColor != "" {
		b.PrimaryColor = expandHexColor(b.PrimaryColor)
		if !hexColor.MatchString(b.PrimaryColor) {
			b.PrimaryColor = ""
		}
	}
	if b.PrimaryColorDark != "" {
		b.PrimaryColorDark = expandHexColor(b.PrimaryColorDark)
		if !hexColor.MatchString(b.PrimaryColorDark) {
			b.PrimaryColorDark = ""
		}
	}
	if b.LogoURL != "" && !isHTTPURL(b.LogoURL) {
		b.LogoURL = ""
	}
	if b.FaviconURL != "" && !isHTTPURL(b.FaviconURL) {
		b.FaviconURL = ""
	}
	if b.PrimaryColor != "" {
		b.PrimaryColor = normalizeLegacyPrimary(b.PrimaryColor)
	}
	if b.PrimaryColor == "" {
		b.PrimaryColor = defaultPrimaryLight
	}
	if b.PrimaryColorDark == "" {
		b.PrimaryColorDark = defaultPrimaryDark
	}
	return b
}

func validateInstanceBranding(in InstanceBranding) error {
	in.CompanyName = strings.TrimSpace(in.CompanyName)
	if utf8.RuneCountInString(in.CompanyName) > 80 {
		return errf(400, "company_name must be at most 80 characters")
	}
	if c := strings.TrimSpace(in.PrimaryColor); c != "" {
		c = expandHexColor(c)
		if !hexColor.MatchString(c) {
			return errf(400, "primary_color must be a hex color")
		}
	}
	if c := strings.TrimSpace(in.PrimaryColorDark); c != "" {
		c = expandHexColor(c)
		if !hexColor.MatchString(c) {
			return errf(400, "primary_color_dark must be a hex color")
		}
	}
	if u := strings.TrimSpace(in.LogoURL); u != "" && !isHTTPURL(u) {
		return errf(400, "logo_url must be an http(s) URL")
	}
	if u := strings.TrimSpace(in.FaviconURL); u != "" && !isHTTPURL(u) {
		return errf(400, "favicon_url must be an http(s) URL")
	}
	return nil
}

func expandHexColor(c string) string {
	c = strings.TrimSpace(c)
	if len(c) == 4 && c[0] == '#' {
		return fmt.Sprintf("#%c%c%c%c%c%c", c[1], c[1], c[2], c[2], c[3], c[3])
	}
	return c
}

func validateWorkspaceAccent(accent string) error {
	accent = strings.TrimSpace(accent)
	if accent == "" {
		return nil
	}
	accent = expandHexColor(accent)
	if !hexColor.MatchString(accent) {
		return errf(400, "accent_color must be a hex color")
	}
	return nil
}

func instanceBrandingAssetKey(kind string) string {
	return fmt.Sprintf("branding/instance/%s", kind)
}

// GetInstanceBranding returns stored instance branding (defaults applied on read).
func (s *Service) GetInstanceBranding(ctx context.Context) (InstanceBranding, error) {
	var raw []byte
	err := s.DB.QueryRow(ctx, `select config from flutics.instance_settings where key = $1`, SettingBranding).Scan(&raw)
	if noRows(err) {
		return normalizeInstanceBranding(InstanceBranding{}), nil
	}
	if err != nil {
		return InstanceBranding{}, err
	}
	return instanceBrandingFromJSON(raw), nil
}

// GetPublicInstanceBranding is safe for unauthenticated clients (no secret fields).
func (s *Service) GetPublicInstanceBranding(ctx context.Context) (InstanceBranding, error) {
	return s.GetInstanceBranding(ctx)
}

// UpdateInstanceBranding replaces instance branding fields.
func (s *Service) UpdateInstanceBranding(ctx context.Context, actorID string, in InstanceBranding) (InstanceBranding, error) {
	if err := validateInstanceBranding(in); err != nil {
		return InstanceBranding{}, err
	}
	cur, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return InstanceBranding{}, err
	}
	next := normalizeInstanceBranding(in)
	next.LogoKey = cur.LogoKey
	next.FaviconKey = cur.FaviconKey
	if in.LogoURL != "" {
		next.LogoKey = ""
	} else if allowedInstanceBrandingStorageKey(strings.TrimSpace(in.LogoKey)) {
		next.LogoKey = strings.TrimSpace(in.LogoKey)
		next.LogoURL = ""
	}
	if in.FaviconURL != "" {
		next.FaviconKey = ""
	} else if allowedInstanceBrandingStorageKey(strings.TrimSpace(in.FaviconKey)) {
		next.FaviconKey = strings.TrimSpace(in.FaviconKey)
		next.FaviconURL = ""
	}
	raw, _ := json.Marshal(next)
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return InstanceBranding{}, err
	}
	if _, err := s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_by, updated_at, org_id) values ($1,$2,$3,now(),$4)
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`, SettingBranding, raw, nullActorUUID(actorID), oid); err != nil {
		return InstanceBranding{}, err
	}
	s.Audit(ctx, "", actorID, "user", "settings.update", SettingBranding, map[string]any{"key": SettingBranding})
	cluster.Notify(ctx, s.DB, cluster.ChanSettings, SettingBranding)
	return next, nil
}

func nullActorUUID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// PutInstanceBrandingAsset stores logo or favicon bytes.
func (s *Service) PutInstanceBrandingAsset(ctx context.Context, actorID, kind string, data []byte, contentType string) (InstanceBranding, error) {
	if kind != "logo" && kind != "favicon" {
		return InstanceBranding{}, errf(400, "kind must be logo or favicon")
	}
	if len(data) == 0 || len(data) > 2<<20 {
		return InstanceBranding{}, errf(400, "file must be between 1 byte and 2 MiB")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := instanceBrandingAssetKey(kind)
	if err := s.Store.Put(ctx, key, data, contentType); err != nil {
		return InstanceBranding{}, errf(500, "could not store %s: %v", kind, err)
	}
	cur, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return InstanceBranding{}, err
	}
	if kind == "logo" {
		cur.LogoKey = key
		cur.LogoURL = ""
	} else {
		cur.FaviconKey = key
		cur.FaviconURL = ""
	}
	return s.UpdateInstanceBranding(ctx, actorID, cur)
}

// GetInstanceBrandingAsset loads stored logo or favicon.
func (s *Service) GetInstanceBrandingAsset(ctx context.Context, kind string) ([]byte, string, error) {
	b, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return nil, "", err
	}
	key := b.LogoKey
	if kind == "favicon" {
		key = b.FaviconKey
	}
	if key == "" || !allowedInstanceBrandingStorageKey(key) {
		return nil, "", ErrNotFound
	}
	data, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, "", ErrNotFound
	}
	ct := "image/png"
	if strings.HasSuffix(key, ".ico") {
		ct = "image/x-icon"
	} else if strings.HasSuffix(key, ".svg") {
		ct = "image/svg+xml"
	}
	return data, ct, nil
}

// ReadInstanceBrandingAsset is a helper for tests and HTTP handlers.
func ReadInstanceBrandingAsset(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}
