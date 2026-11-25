package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
)

func centralLoginURL(issuer, orgSlug, returnPath string) string {
	base := strings.TrimRight(strings.TrimSpace(issuer), "/")
	if base == "" {
		return "/login"
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	if orgSlug != "" {
		q.Set("org", orgSlug)
	}
	if returnPath != "" {
		q.Set("return", returnPath)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) hasValidBrowserSession(r *http.Request) bool {
	ck, err := r.Cookie(sessionCookie)
	if err != nil || ck.Value == "" {
		return false
	}
	_, err = s.Svc.SessionByToken(r.Context(), ck.Value)
	return err == nil
}

func shellPathRequiresCentralLogin(r *http.Request) bool {
	p := r.URL.Path
	if strings.HasPrefix(p, "/assets/") {
		return false
	}
	if strings.HasPrefix(p, "/p/") {
		return false
	}
	return true
}

func (s *Server) maybeRedirectCentralLogin(w http.ResponseWriter, r *http.Request) bool {
	if !s.Svc.Cfg.Cell.Mode {
		return false
	}
	ro, ok := core.RequestOrgFrom(r.Context())
	if !ok {
		return false
	}
	if !shellPathRequiresCentralLogin(r) {
		return false
	}
	if !wantsHTMLResponse(r) && r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if s.hasValidBrowserSession(r) {
		return false
	}
	ret := r.URL.RequestURI()
	if p, ok := cell.SafeReturnPath(ret); ok {
		ret = p
	} else {
		ret = "/"
	}
	loc := centralLoginURL(s.Svc.Cfg.Cell.CPIssuer, string(ro.Slug), ret)
	http.Redirect(w, r, loc, http.StatusFound)
	return true
}
