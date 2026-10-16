package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

)

// WorkspaceBranding is public-facing workspace chrome (defaults to Meadow in the UI).
type WorkspaceBranding struct {
	BrandName    string `json:"brand_name,omitempty"`
	LogoURL      string `json:"logo_url,omitempty"`
	LogoKey      string `json:"logo_key,omitempty"`
	PrimaryColor string `json:"primary_color,omitempty"`
	FaviconURL   string `json:"favicon_url,omitempty"`
	FaviconKey   string `json:"favicon_key,omitempty"`
}

const (
	defaultBrandName    = "Meadow"
	defaultPrimaryLight = "#059669"
	defaultPrimaryDark  = "#34d399"
)

var hexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func normalizeBranding(b WorkspaceBranding) WorkspaceBranding {
	b.BrandName = strings.TrimSpace(b.BrandName)
	b.LogoURL = strings.TrimSpace(b.LogoURL)
	b.PrimaryColor = strings.TrimSpace(b.PrimaryColor)
	b.FaviconURL = strings.TrimSpace(b.FaviconURL)
	if b.PrimaryColor != "" && !hexColor.MatchString(b.PrimaryColor) {
		b.PrimaryColor = ""
	}
	if b.LogoURL != "" && !isHTTPURL(b.LogoURL) {
		b.LogoURL = ""
	}
	if b.FaviconURL != "" && !isHTTPURL(b.FaviconURL) {
		b.FaviconURL = ""
	}
	return b
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func brandingFromJSON(raw []byte) WorkspaceBranding {
	if len(raw) == 0 {
		return WorkspaceBranding{}
	}
	var b WorkspaceBranding
	json.Unmarshal(raw, &b)
	return normalizeBranding(b)
}

func (b WorkspaceBranding) DisplayName(fallback string) string {
	if b.BrandName != "" {
		return b.BrandName
	}
	if fallback != "" {
		return fallback
	}
	return defaultBrandName
}

func (b WorkspaceBranding) ResolvedPrimary(dark bool) string {
	if b.PrimaryColor != "" {
		return b.PrimaryColor
	}
	if dark {
		return defaultPrimaryDark
	}
	return defaultPrimaryLight
}

func brandingAssetKey(wsID, kind string) string {
	return fmt.Sprintf("branding/%s/%s", wsID, kind)
}

// GetWorkspaceBranding returns branding for a workspace the caller can access.
func (s *Service) GetWorkspaceBranding(ctx context.Context, wsID string) (WorkspaceBranding, error) {
	var raw []byte
	err := s.DB.QueryRow(ctx, `select branding from meadow.workspaces where id = $1`, wsID).Scan(&raw)
	if noRows(err) {
		return WorkspaceBranding{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceBranding{}, err
	}
	return brandingFromJSON(raw), nil
}

// GetPublicWorkspaceBranding returns branding by workspace slug (no auth).
func (s *Service) GetPublicWorkspaceBranding(ctx context.Context, slug string) (*Workspace, WorkspaceBranding, error) {
	var raw []byte
	w := &Workspace{}
	err := s.DB.QueryRow(ctx, `select w.id, w.org_id, o.name, w.slug, w.name, w.branding
		from meadow.workspaces w join meadow.orgs o on o.id = w.org_id where w.slug = $1`, slug).
		Scan(&w.ID, &w.OrgID, &w.OrgName, &w.Slug, &w.Name, &raw)
	if noRows(err) {
		return nil, WorkspaceBranding{}, ErrNotFound
	}
	if err != nil {
		return nil, WorkspaceBranding{}, err
	}
	return w, brandingFromJSON(raw), nil
}

// UpdateWorkspaceBranding replaces branding fields (empty strings clear optional URLs).
func (s *Service) UpdateWorkspaceBranding(ctx context.Context, wsID, actorID, actorEmail string, in WorkspaceBranding) (WorkspaceBranding, error) {
	cur, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	next := normalizeBranding(in)
	if in.LogoURL != "" {
		next.LogoKey = ""
	} else if in.LogoKey != "" {
		next.LogoKey = in.LogoKey
		next.LogoURL = ""
	} else {
		next.LogoKey = cur.LogoKey
	}
	if in.FaviconURL != "" {
		next.FaviconKey = ""
	} else if in.FaviconKey != "" {
		next.FaviconKey = in.FaviconKey
		next.FaviconURL = ""
	} else {
		next.FaviconKey = cur.FaviconKey
	}
	raw, _ := json.Marshal(next)
	tag, err := s.DB.Exec(ctx, `update meadow.workspaces set branding = $2::jsonb where id = $1`, wsID, raw)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	if tag.RowsAffected() == 0 {
		return WorkspaceBranding{}, ErrNotFound
	}
	s.Audit(ctx, wsID, actorID, actorEmail, "workspace.branding.update", wsID, map[string]any{
		"brand_name": next.BrandName, "primary_color": next.PrimaryColor,
		"has_logo_url": next.LogoURL != "" || next.LogoKey != "", "has_favicon": next.FaviconURL != "" || next.FaviconKey != "",
	})
	return next, nil
}

// PutBrandingAsset stores logo or favicon bytes and updates branding keys.
func (s *Service) PutBrandingAsset(ctx context.Context, wsID, actorID, actorEmail, kind string, data []byte, contentType string) (WorkspaceBranding, error) {
	if kind != "logo" && kind != "favicon" {
		return WorkspaceBranding{}, errf(400, "kind must be logo or favicon")
	}
	if len(data) == 0 || len(data) > 2<<20 {
		return WorkspaceBranding{}, errf(400, "file must be between 1 byte and 2 MiB")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := brandingAssetKey(wsID, kind)
	if err := s.Store.Put(ctx, key, data, contentType); err != nil {
		return WorkspaceBranding{}, errf(500, "could not store %s: %v", kind, err)
	}
	cur, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	if kind == "logo" {
		cur.LogoKey = key
		cur.LogoURL = ""
	} else {
		cur.FaviconKey = key
		cur.FaviconURL = ""
	}
	return s.UpdateWorkspaceBranding(ctx, wsID, actorID, actorEmail, cur)
}

// GetBrandingAsset loads a stored logo or favicon.
func (s *Service) GetBrandingAsset(ctx context.Context, wsID, kind string) ([]byte, string, error) {
	b, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return nil, "", err
	}
	key := b.LogoKey
	if kind == "favicon" {
		key = b.FaviconKey
	}
	if key == "" {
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
	} else if strings.HasSuffix(key, ".jpg") || strings.HasSuffix(key, ".jpeg") {
		ct = "image/jpeg"
	}
	return data, ct, nil
}
