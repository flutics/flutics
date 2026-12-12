package server

import (
	"encoding/json"
	"io"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// appCaller admits only an active internal user holding an app token for the
// app in the path, who may open it. PATs, service and OAuth tokens, cookies,
// anonymous and external callers are rejected.
func (s *Server) appCaller(c *Ctx) (*core.AppRef, error) { return s.appCallerAction(c, false) }

// appCallerAction is appCaller with the workspace permission the endpoint needs.
func (s *Server) appCallerAction(c *Ctx, action bool) (*core.AppRef, error) {
	if c.P.Kind != "app" {
		return nil, &core.Error{Status: 403, Msg: "this endpoint requires an app token"}
	}
	a, err := s.rtAppFromPath(c)
	if err != nil {
		return nil, err
	}
	if c.P.UserID == "" {
		return nil, &core.Error{Status: 403, Msg: "sign in to use this endpoint"}
	}
	ctx := c.R.Context()
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return nil, err
	}
	if u.Kind == "external" || u.Status != "active" {
		return nil, &core.Error{Status: 403, Msg: "this user cannot use this endpoint"}
	}
	perms, err := rbac.Effective(ctx, s.Svc.DB, u.ID, a.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return a, s.appAccess(ctx, u.ID, a, action, perms)
}

func (s *Server) cacheGet(c *Ctx) error {
	a, err := s.appCaller(c)
	if err != nil {
		return err
	}
	var b struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(io.LimitReader(c.R.Body, 4096)).Decode(&b); err != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	v, err := s.Svc.CacheGet(c.R.Context(), a.ID, c.P.UserID, c.Param("namespace"), b.Key)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"value": v})
}
