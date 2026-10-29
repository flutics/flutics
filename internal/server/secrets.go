package server

import (
	"github.com/meadow-platform/meadow/internal/core"
)

func (s *Server) listWorkspaceSecrets(c *Ctx) error {
	out, err := s.Svc.ListWorkspaceSecrets(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) putWorkspaceSecret(c *Ctx) error {
	var body struct {
		Value       string `json:"value"`
		Kind        string `json:"kind"`
		Description string `json:"description"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	var val []byte
	if body.Value != "" {
		val = []byte(body.Value)
	}
	out, err := s.Svc.PutWorkspaceSecret(c.R.Context(), c.WS.ID, c.Param("name"), core.SecretPutInput{
		Value: val, Kind: body.Kind, Description: body.Description,
	}, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) deleteWorkspaceSecret(c *Ctx) error {
	if err := s.Svc.DeleteWorkspaceSecret(c.R.Context(), c.WS.ID, c.Param("name"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) listInstanceSecrets(c *Ctx) error {
	out, err := s.Svc.ListInstanceSecrets(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) putInstanceSecret(c *Ctx) error {
	var body struct {
		Value       string `json:"value"`
		Kind        string `json:"kind"`
		Description string `json:"description"`
		AppsMayUse  *bool  `json:"apps_may_use"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	var val []byte
	if body.Value != "" {
		val = []byte(body.Value)
	}
	out, err := s.Svc.PutInstanceSecret(c.R.Context(), c.Param("name"), core.SecretPutInput{
		Value: val, Kind: body.Kind, Description: body.Description, AppsMayUse: body.AppsMayUse,
	}, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) deleteInstanceSecret(c *Ctx) error {
	if err := s.Svc.DeleteInstanceSecret(c.R.Context(), c.Param("name"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
