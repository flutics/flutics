package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// WorkspaceBranding is per-workspace chrome (icon + accent). Company branding lives on the instance.
type WorkspaceBranding struct {
	IconURL     string `json:"icon_url,omitempty"`
	IconKey     string `json:"icon_key,omitempty"`
	AccentColor string `json:"accent_color,omitempty"`
	// Legacy fields (read/migrate only; stripped on write).
	BrandName    string `json:"brand_name,omitempty"`
	LogoURL      string `json:"logo_url,omitempty"`
	LogoKey      string `json:"logo_key,omitempty"`
	PrimaryColor string `json:"primary_color,omitempty"`
	FaviconURL   string `json:"favicon_url,omitempty"`
	FaviconKey   string `json:"favicon_key,omitempty"`
}

const (
	defaultBrandName          = "Flutics"
	defaultPrimaryLight       = "#047857"
	defaultPrimaryDark        = "#34d399"
	legacyDefaultPrimaryLight = "#059669"
)

// normalizeLegacyPrimary maps the old default green stored by early installs
// to the current default, matching the shell's client-side migration.
func normalizeLegacyPrimary(c string) string {
	if strings.EqualFold(strings.TrimSpace(c), legacyDefaultPrimaryLight) {
		return defaultPrimaryLight
	}
	return c
}

var hexColor = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func normalizeBranding(b WorkspaceBranding) WorkspaceBranding {
	b.IconURL = strings.TrimSpace(b.IconURL)
	b.AccentColor = strings.TrimSpace(b.AccentColor)
	if b.AccentColor == "" {
		b.AccentColor = strings.TrimSpace(b.PrimaryColor)
	}
	if b.IconURL == "" {
		b.IconURL = strings.TrimSpace(b.LogoURL)
	}
	if b.IconKey == "" {
		b.IconKey = strings.TrimSpace(b.LogoKey)
	}
	if b.AccentColor != "" {
		b.AccentColor = expandHexColor(b.AccentColor)
		if !hexColor.MatchString(b.AccentColor) {
			b.AccentColor = ""
		}
	}
	if b.IconURL != "" && !isHTTPURL(b.IconURL) {
		b.IconURL = ""
	}
	return WorkspaceBranding{IconURL: b.IconURL, IconKey: b.IconKey, AccentColor: b.AccentColor}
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

func (b WorkspaceBranding) ResolvedAccent(dark bool) string {
	if b.AccentColor != "" {
		return b.AccentColor
	}
	if dark {
		return defaultPrimaryDark
	}
	return defaultPrimaryLight
}

func brandingAssetKey(wsID, kind string) string {
	return fmt.Sprintf("branding/%s/%s", wsID, kind)
}

func allowedWorkspaceBrandingStorageKey(wsID, key string) bool {
	if key == "" || strings.Contains(key, "..") {
		return false
	}
	prefix := "branding/" + wsID + "/"
	return strings.HasPrefix(key, prefix) && !strings.Contains(strings.TrimPrefix(key, prefix), "/")
}

func allowedInstanceBrandingStorageKey(key string) bool {
	if key == "" || strings.Contains(key, "..") {
		return false
	}
	return strings.HasPrefix(key, "branding/instance/") && !strings.Contains(strings.TrimPrefix(key, "branding/instance/"), "/")
}

// GetWorkspaceBranding returns branding for a workspace the caller can access.
func (s *Service) GetWorkspaceBranding(ctx context.Context, wsID string) (WorkspaceBranding, error) {
	var raw []byte
	err := s.DB.QueryRow(ctx, `select branding from flutics.workspaces where id = $1`, wsID).Scan(&raw)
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
		from flutics.workspaces w join flutics.orgs o on o.id = w.org_id where w.slug = $1`, slug).
		Scan(&w.ID, &w.OrgID, &w.OrgName, &w.Slug, &w.Name, &raw)
	if noRows(err) {
		return nil, WorkspaceBranding{}, ErrNotFound
	}
	if err != nil {
		return nil, WorkspaceBranding{}, err
	}
	return w, brandingFromJSON(raw), nil
}

// UpdateWorkspaceBranding replaces workspace icon/accent fields.
func (s *Service) UpdateWorkspaceBranding(ctx context.Context, wsID, actorID, actorEmail string, in WorkspaceBranding) (WorkspaceBranding, error) {
	if err := validateWorkspaceAccent(in.AccentColor); err != nil {
		return WorkspaceBranding{}, err
	}
	if u := strings.TrimSpace(in.IconURL); u != "" && !isHTTPURL(u) {
		return WorkspaceBranding{}, errf(400, "icon_url must be an http(s) URL")
	}
	cur, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	next := WorkspaceBranding{
		AccentColor: strings.TrimSpace(in.AccentColor),
		IconURL:     strings.TrimSpace(in.IconURL),
		IconKey:     cur.IconKey,
	}
	if in.IconURL != "" {
		next.IconKey = ""
	} else if allowedWorkspaceBrandingStorageKey(wsID, strings.TrimSpace(in.IconKey)) {
		next.IconKey = strings.TrimSpace(in.IconKey)
		next.IconURL = ""
	}
	next = normalizeBranding(next)
	raw, _ := json.Marshal(next)
	tag, err := s.DB.Exec(ctx, `update flutics.workspaces set branding = $2::jsonb where id = $1`, wsID, raw)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	if tag.RowsAffected() == 0 {
		return WorkspaceBranding{}, ErrNotFound
	}
	s.Audit(ctx, wsID, actorID, actorEmail, "workspace.branding.update", wsID, map[string]any{
		"accent_color": next.AccentColor, "has_icon": next.IconURL != "" || next.IconKey != "",
	})
	return next, nil
}

// PutBrandingAsset stores a workspace icon.
func (s *Service) PutBrandingAsset(ctx context.Context, wsID, actorID, actorEmail, kind string, data []byte, contentType string) (WorkspaceBranding, error) {
	if kind != "icon" && kind != "logo" {
		return WorkspaceBranding{}, errf(400, "kind must be icon")
	}
	if len(data) == 0 || len(data) > 2<<20 {
		return WorkspaceBranding{}, errf(400, "file must be between 1 byte and 2 MiB")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := brandingAssetKey(wsID, "icon")
	if err := s.Store.Put(ctx, key, data, contentType); err != nil {
		return WorkspaceBranding{}, errf(500, "could not store icon: %v", err)
	}
	cur, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return WorkspaceBranding{}, err
	}
	cur.IconKey = key
	cur.IconURL = ""
	return s.UpdateWorkspaceBranding(ctx, wsID, actorID, actorEmail, cur)
}

func (s *Service) WorkspaceBrandingIconAvailable(ctx context.Context, wsID, key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	if !allowedWorkspaceBrandingStorageKey(wsID, key) {
		return false
	}
	_, err := s.Store.Get(ctx, key)
	return err == nil
}

// GetBrandingAsset loads a stored workspace icon (legacy logo path redirects here).
func (s *Service) GetBrandingAsset(ctx context.Context, wsID, kind string) ([]byte, string, error) {
	if kind == "logo" {
		kind = "icon"
	}
	if kind != "icon" && kind != "favicon" {
		return nil, "", errf(400, "kind must be icon")
	}
	if kind == "favicon" {
		return s.GetInstanceBrandingAsset(ctx, "favicon")
	}
	b, err := s.GetWorkspaceBranding(ctx, wsID)
	if err != nil {
		return nil, "", err
	}
	key := b.IconKey
	if key == "" || !allowedWorkspaceBrandingStorageKey(wsID, key) {
		return nil, "", ErrNotFound
	}
	data, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, "", ErrNotFound
	}
	ct := "image/png"
	if strings.HasSuffix(key, ".svg") {
		ct = "image/svg+xml"
	} else if strings.HasSuffix(key, ".jpg") || strings.HasSuffix(key, ".jpeg") {
		ct = "image/jpeg"
	}
	return data, ct, nil
}
