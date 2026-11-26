package core

import (
	"context"
	"strings"

	"github.com/flutics/flutics/internal/approute"
)

type requestPublicOriginKey struct{}

// WithRequestPublicOrigin stores the org shell origin resolved from the HTTP request (cell mode).
func WithRequestPublicOrigin(ctx context.Context, origin string) context.Context {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return ctx
	}
	return context.WithValue(ctx, requestPublicOriginKey{}, origin)
}

// RequestPublicOriginFrom returns an explicit shell origin when middleware set one.
func RequestPublicOriginFrom(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(requestPublicOriginKey{}).(string)
	return v, ok && v != ""
}

// PublicShellOrigin is the origin for shareable app links (url, public_url) in API and MCP payloads.
// In cell mode this is https://{orgSlug}.{baseDomain}, not the cell-wide FLUTICS_PUBLIC_URL.
func (s *Service) PublicShellOrigin(ctx context.Context) string {
	if v, ok := RequestPublicOriginFrom(ctx); ok {
		return v
	}
	if s.Cfg.Cell.Mode {
		if ro, ok := RequestOrgFrom(ctx); ok && ro.Slug != "" {
			base := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Cfg.Cell.BaseDomain)), ".")
			if base != "" {
				scheme := "https"
				if s.Cfg.InsecureCookies {
					scheme = "http"
				}
				return scheme + "://" + strings.ToLower(string(ro.Slug)) + "." + base
			}
		}
	}
	return strings.TrimRight(s.Cfg.PublicURL, "/")
}

// ContentOriginForSlug is the app content origin for one org. In cell mode with
// FLUTICS_CONTENT_BASE_DOMAIN each org gets https://{orgSlug}.{contentBaseDomain}.
func (s *Service) ContentOriginForSlug(slug string) string {
	base := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s.Cfg.Cell.ContentBaseDomain)), ".")
	if !s.Cfg.Cell.Mode || base == "" || slug == "" {
		return strings.TrimRight(s.Cfg.ContentURL, "/")
	}
	scheme := "https"
	if s.Cfg.InsecureCookies {
		scheme = "http"
	}
	return scheme + "://" + strings.ToLower(slug) + "." + base
}

// ContentOrigin is ContentOriginForSlug for the request org.
func (s *Service) ContentOrigin(ctx context.Context) string {
	var slug string
	if ro, ok := RequestOrgFrom(ctx); ok {
		slug = string(ro.Slug)
	}
	return s.ContentOriginForSlug(slug)
}

// ShellAppURL builds the signed-in shell link for an app on the request org's public origin.
func (s *Service) ShellAppURL(ctx context.Context, wsSlug, appSlug string) string {
	return approute.ShellURL(s.PublicShellOrigin(ctx), wsSlug, appSlug)
}
