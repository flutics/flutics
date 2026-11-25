package server

import (
	"net/http"
	"strings"

	"github.com/flutics/flutics/internal/core"
)

func requestOrigin(s *Server, r *http.Request) string {
	if !s.Svc.Cfg.Cell.Mode {
		return strings.TrimRight(s.Svc.Cfg.PublicURL, "/")
	}
	scheme := "https"
	if r.TLS == nil {
		if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
			scheme = p
		} else {
			scheme = "http"
		}
	}
	return scheme + "://" + stripPort(r.Host)
}

func scimBasePath(r *http.Request) string {
	if core.OrgURLInPath(r.Context()) {
		if ro, ok := core.RequestOrgFrom(r.Context()); ok && ro.Slug != "" {
			return "/orgs/" + string(ro.Slug) + "/scim/v2"
		}
	}
	return "/scim/v2"
}

func ssoBasePath(r *http.Request) string {
	if core.OrgURLInPath(r.Context()) {
		if ro, ok := core.RequestOrgFrom(r.Context()); ok && ro.Slug != "" {
			return "/orgs/" + string(ro.Slug) + "/sso"
		}
	}
	return "/sso"
}
