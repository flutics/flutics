package server

import (
	"github.com/meadow-platform/meadow/internal/core"
)

func secretPutInput(body struct {
	Value       string `json:"value"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	AppsMayUse  *bool  `json:"apps_may_use"`
}) core.SecretPutInput {
	var val []byte
	if body.Value != "" {
		val = []byte(body.Value)
	}
	return core.SecretPutInput{Value: val, Kind: body.Kind, Description: body.Description, AppsMayUse: body.AppsMayUse}
}

// ponytail: instance_admin today means Owner on any workspace (see MDW-106); these routes trust that gate only.
func (s *Server) resolveAdminWorkspaceID(c *Ctx) (string, error) {
	raw := c.Param("ws_id")
	if !core.ValidUUID(raw) {
		return "", errf(400, "invalid workspace id")
	}
	var ok bool
	if err := s.Svc.DB.QueryRow(c.R.Context(), `select exists(select 1 from meadow.workspaces where id = $1)`, raw).Scan(&ok); err != nil {
		return "", err
	}
	if !ok {
		return "", core.ErrNotFound
	}
	return raw, nil
}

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

func (s *Server) patchWorkspaceSecret(c *Ctx) error {
	var body struct {
		Kind        *string `json:"kind"`
		Description *string `json:"description"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	out, err := s.Svc.PatchWorkspaceSecret(c.R.Context(), c.WS.ID, c.Param("name"), core.SecretPatchInput{
		Kind: body.Kind, Description: body.Description,
	}, c.P.UserID, false)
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
	out, err := s.Svc.PutInstanceSecret(c.R.Context(), c.Param("name"), secretPutInput(body), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) patchInstanceSecret(c *Ctx) error {
	var body struct {
		Kind        *string `json:"kind"`
		Description *string `json:"description"`
		AppsMayUse  *bool   `json:"apps_may_use"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	out, err := s.Svc.PatchInstanceSecret(c.R.Context(), c.Param("name"), core.SecretPatchInput{
		Kind: body.Kind, Description: body.Description, AppsMayUse: body.AppsMayUse,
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

func (s *Server) listAdminWorkspaceSecrets(c *Ctx) error {
	wsID, err := s.resolveAdminWorkspaceID(c)
	if err != nil {
		return err
	}
	out, err := s.Svc.ListWorkspaceSecrets(c.R.Context(), wsID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) putAdminWorkspaceSecret(c *Ctx) error {
	wsID, err := s.resolveAdminWorkspaceID(c)
	if err != nil {
		return err
	}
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
	out, err := s.Svc.PutWorkspaceSecretAsInstanceAdmin(c.R.Context(), wsID, c.Param("name"), core.SecretPutInput{
		Value: val, Kind: body.Kind, Description: body.Description,
	}, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) patchAdminWorkspaceSecret(c *Ctx) error {
	wsID, err := s.resolveAdminWorkspaceID(c)
	if err != nil {
		return err
	}
	var body struct {
		Kind        *string `json:"kind"`
		Description *string `json:"description"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	out, err := s.Svc.PatchWorkspaceSecret(c.R.Context(), wsID, c.Param("name"), core.SecretPatchInput{
		Kind: body.Kind, Description: body.Description,
	}, c.P.UserID, true)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) deleteAdminWorkspaceSecret(c *Ctx) error {
	wsID, err := s.resolveAdminWorkspaceID(c)
	if err != nil {
		return err
	}
	if err := s.Svc.DeleteWorkspaceSecretAsInstanceAdmin(c.R.Context(), wsID, c.Param("name"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func errf(status int, msg string) *core.Error {
	return &core.Error{Status: status, Msg: msg}
}
