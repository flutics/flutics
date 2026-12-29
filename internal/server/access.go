package server

import (
	"context"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// appAccess is the single answer to "can this user open or run this app"
// (FOLDERS_DESIGN_REVIEW.md §4, §8e). The three former copies in routes.go,
// rt_deliveries.go and audience_handlers.go now call this.
//
// Absence of a workspace role is the identity, not denial: a non-member with an
// active Viewer share may open the app and run read-only queries under the
// app's own RLS, and manifest allow_shared actions only. Shares never enter
// c.Perms and never grant management (publish/delete/move/share). Perms are
// passed in because callers already intersect token/OAuth scopes.
func (s *Server) appAccess(ctx context.Context, userID string, a *core.AppRef, action bool, perms rbac.Set) error {
	if userID == "" {
		return nil // anonymous/public paths enforce audience + capability links elsewhere
	}
	need := rbac.AppsRead
	if action {
		need = rbac.AppsExecute
	}
	if perms.Has(need) {
		return nil
	}
	if s.Svc.UserHasShareOnApp(ctx, userID, a.ID) {
		if !action {
			return nil
		}
		if s.Svc.UserShareCanExecuteOnApp(ctx, userID, a.ID) {
			return nil
		}
		return &core.Error{Status: 403, Msg: "missing permission " + need}
	}
	if s.Svc.IsMember(ctx, a.WorkspaceID, userID) {
		return &core.Error{Status: 403, Msg: "missing permission " + need}
	}
	// A5: a non-member without a share must not learn that the app exists.
	return core.ErrNotFound
}

// sharedRouteAllowlist is the exact-path allowlist for a share-only principal
// (spec §8g-1). The catalog, manifest, workspace settings, roles, audit and
// every management verb stay 404. Because these are route templates, adding a
// new app-surface route requires an explicit entry here.
var sharedRouteAllowlist = map[string]bool{
	"GET /api/v1/workspaces/{ws}":                           true,
	"GET /api/v1/w/{ws}/apps/{slug}":                        true,
	"GET /api/v1/workspaces/{ws}/agent/tools":               true,
	"POST /api/v1/workspaces/{ws}/agent/call":               true,
	"POST /api/v1/w/{ws}/apps/{slug}/token":                 true,
	"POST /api/v1/w/{ws}/apps/{slug}/queries/{id}":          true,
	"POST /api/v1/w/{ws}/apps/{slug}/actions/{id}":          true,
	"POST /api/v1/w/{ws}/apps/{slug}/documents/{id}/render": true,
}

func sharedRouteAllowed(method, path string) bool {
	return sharedRouteAllowlist[method+" "+path]
}
