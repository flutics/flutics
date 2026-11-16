package server

import (
	"strings"

	"github.com/meadow-platform/meadow/internal/configfile"
	"github.com/meadow-platform/meadow/internal/core"
)

// ---- instance identity (MDW-106) ----

func (s *Server) getInstanceIdentity(c *Ctx) error {
	v, err := s.Svc.GetInstanceIdentity(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(v)
}

// putInstanceIdentity stores the provider and the rule list in one call, the
// same shape platform.yaml uses. An empty client_secret keeps the stored one.
func (s *Server) putInstanceIdentity(c *Ctx) error {
	var in struct {
		OIDC     *core.IdPConfig         `json:"oidc"`
		Mappings []configfile.IdPMapping `json:"mappings"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	for i := range in.Mappings {
		in.Mappings[i].Group = strings.TrimSpace(in.Mappings[i].Group)
		in.Mappings[i].Workspace = strings.TrimSpace(in.Mappings[i].Workspace)
		in.Mappings[i].Role = strings.TrimSpace(in.Mappings[i].Role)
		if in.Mappings[i].Group == "" || in.Mappings[i].Workspace == "" || in.Mappings[i].Role == "" {
			return &core.Error{Status: 400, Msg: "every mapping needs group, workspace and role"}
		}
	}
	res, err := s.Svc.SetInstanceIdentity(c.R.Context(), c.P.UserID, in.OIDC, in.Mappings)
	if err != nil {
		return err
	}
	s.oidc.clear()
	view, err := s.Svc.GetInstanceIdentity(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"identity": view, "result": res})
}

func (s *Server) listInstanceSCIMTokens(c *Ctx) error {
	toks, err := s.Svc.ListSCIMTokens(c.R.Context(), "")
	if err != nil {
		return err
	}
	return c.OK(toks)
}

func (s *Server) createInstanceSCIMToken(c *Ctx) error {
	var in struct {
		ExpiresInDays int `json:"expires_in_days"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	raw, err := s.Svc.CreateSCIMToken(c.R.Context(), "", c.P.UserID, in.ExpiresInDays)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "scim.token.create", "instance", nil)
	return c.JSON(201, map[string]any{"token": raw, "scim_base_url": s.Svc.Cfg.PublicURL + "/scim/v2"})
}

func (s *Server) revokeInstanceSCIMToken(c *Ctx) error {
	id := c.Param("id")
	if err := s.Svc.RevokeSCIMToken(c.R.Context(), "", id); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "scim.token.revoke", id, nil)
	return c.OK(map[string]any{"ok": true})
}

// reconcileInstanceIdentity re-evaluates every rule now that a directory
// provider changed, so grants match the new membership without waiting for a
// sign-in.
func (s *Server) reconcileInstanceIdentity(c *Ctx) error {
	granted, revoked, err := s.Svc.ReconcileAllIdPRoles(c.R.Context())
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "identity.reconcile", "", map[string]any{"granted": granted, "revoked": revoked})
	return c.OK(map[string]any{"granted": granted, "revoked": revoked})
}
