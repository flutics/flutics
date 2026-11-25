package server

import "strings"

// routeIntentionallyPublic is true for routes registered with Auth=Public that are not
// under /api/v1/auth/ or /api/v1/public/. The permission audit test uses this list.
func routeIntentionallyPublic(r Route) bool {
	switch {
	case r.Path == "/cli/authorize":
		// GET: unauthenticated browser entry (redirects to login or central login).
		// POST: HTML form carries CSRF in the body, not X-CSRF-Token (see cliAuthorizeApprove).
		return true
	case r.Path == "/api/v1/manifest/schema":
		return true
	case strings.HasPrefix(r.Path, "/api/v1/rt/files/"):
		return true
	case strings.HasPrefix(r.Path, "/api/v1/rt/deliveries/"):
		return true
	default:
		return false
	}
}
