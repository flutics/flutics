package server

import (
	"net/http"

	"github.com/meadow-platform/meadow/internal/core"
)

func (s *Server) listAdminConnections(c *Ctx) error {
	cs, err := s.Svc.ListAdminConnections(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(cs)
}

func (s *Server) createAdminConnection(c *Ctx) error {
	var in core.AdminConnectionInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	out, err := s.Svc.CreateAdminConnection(c.R.Context(), c.P.UserID, in)
	if err != nil {
		return err
	}
	return c.JSON(201, out)
}

func (s *Server) listAvailableConnections(c *Ctx) error {
	cs, err := s.Svc.ListAvailableConnections(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(cs)
}

func (s *Server) enableWorkspaceConnection(c *Ctx) error {
	var body struct {
		ConnectionID string   `json:"connection_id"`
		Alias        string   `json:"alias"`
		RequireGroup string   `json:"require_group"`
		AllowedRoles []string `json:"allowed_roles"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	if err := s.Svc.EnableWorkspaceConnection(c.R.Context(), c.WS.ID, c.P.UserID, body.ConnectionID, body.Alias, body.RequireGroup, body.AllowedRoles); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) snowflakeOAuthStart(c *Ctx) error {
	connID := c.R.URL.Query().Get("connection_id")
	returnTo := c.R.URL.Query().Get("return_to")
	u, err := s.Svc.SnowflakeOAuthStartURL(c.R.Context(), c.P.UserID, connID, returnTo)
	if err != nil {
		return err
	}
	http.Redirect(c.W, c.R, u, http.StatusFound)
	return nil
}

func (s *Server) snowflakeOAuthCallback(c *Ctx) error {
	code := c.R.URL.Query().Get("code")
	state := c.R.URL.Query().Get("state")
	ret, err := s.Svc.CompleteSnowflakeOAuthCallback(c.R.Context(), code, state)
	if err != nil {
		return err
	}
	http.Redirect(c.W, c.R, ret, http.StatusFound)
	return nil
}

func (s *Server) snowflakeOAuthStatus(c *Ctx) error {
	st, err := s.Svc.SnowflakeOAuthStatus(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(st)
}

func (s *Server) snowflakeOAuthDisconnect(c *Ctx) error {
	if err := s.Svc.DisconnectSnowflakeOAuth(c.R.Context(), c.P.UserID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
