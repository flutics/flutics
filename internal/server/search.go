package server

import (
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// searchCaller authorizes the workspace-wide links and search endpoints: a
// signed-in internal user holding apps:read, directly or through an app token
// (which the router does not check against roles).
func (s *Server) searchCaller(c *Ctx) (*core.Identity, error) {
	ctx := c.R.Context()
	if c.P.UserID == "" || c.P.Kind == "service" {
		return nil, &core.Error{Status: 403, Msg: "sign in to use search"}
	}
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return nil, err
	}
	if u.Kind == "external" || u.Status != "active" {
		return nil, &core.Error{Status: 403, Msg: "this user cannot use search"}
	}
	perms := c.Perms
	if c.P.Kind == "app" {
		if perms, err = rbac.Effective(ctx, s.Svc.DB, u.ID, c.WS.ID); err != nil {
			return nil, err
		}
	}
	if !perms.Has(rbac.AppsRead) {
		return nil, &core.Error{Status: 403, Msg: "missing permission " + rbac.AppsRead}
	}
	return s.runtimeIdentity(c, c.WS.ID)
}

// workspaceLinks: GET /w/{ws}/links, every app's `links:` so an app can build a deep link into another.
func (s *Server) workspaceLinks(c *Ctx) error {
	if _, err := s.searchCaller(c); err != nil {
		return err
	}
	apps, err := s.Svc.LinkedApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	out := map[string]map[string]string{}
	for _, a := range apps {
		if len(a.Links) > 0 {
			out[a.Slug] = a.Links
		}
	}
	return c.OK(map[string]any{"links": out})
}

// workspaceSearch: POST /w/{ws}/search {q, limit?}, fans out to each app's `search:` query as the caller.
func (s *Server) workspaceSearch(c *Ctx) error {
	id, err := s.searchCaller(c)
	if err != nil {
		return err
	}
	var in struct {
		Q     string `json:"q"`
		Limit int    `json:"limit"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Limit <= 0 || in.Limit > 50 {
		in.Limit = 20
	}
	apps, err := s.Svc.LinkedApps(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	hits, errs := s.Svc.SearchApps(c.R.Context(), apps, in.Q, in.Limit, id)
	return c.OK(map[string]any{"results": hits, "errors": errs})
}
