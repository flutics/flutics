package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpbilling"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/google/uuid"
)

func (s *Server) managedBillingAvailable() bool {
	cell := s.Svc.Cfg.Cell
	return cell.Mode && cell.ManagedPolicy == config.ManagedPolicyOperator
}

func (s *Server) requireManagedBilling(c *Ctx) error {
	if !s.managedBillingAvailable() {
		return &core.Error{Status: 404, Msg: "not found"}
	}
	return nil
}

func (s *Server) cpOrgOrigin() string {
	cell := s.Svc.Cfg.Cell
	if o := strings.TrimSpace(cell.CPOrgOrigin); o != "" {
		return o
	}
	return strings.TrimSpace(cell.CPAdminOrigin)
}

func (s *Server) billingSigningKey() (ed25519.PrivateKey, string, error) {
	cell := s.Svc.Cfg.Cell
	raw := strings.TrimSpace(cell.BillingAssertionKey)
	if raw == "" {
		return nil, "", &core.Error{Status: 503, Msg: "billing is not configured on this cell"}
	}
	seed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		seed, err = base64.StdEncoding.DecodeString(raw)
	}
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, "", &core.Error{Status: 503, Msg: "billing signing key is invalid"}
	}
	kid := strings.TrimSpace(cell.CellID)
	if kid == "" {
		kid = "cell"
	}
	return ed25519.NewKeyFromSeed(seed), kid, nil
}

func (s *Server) mintBillingAssertion(c *Ctx, perms []string) (string, error) {
	key, kid, err := s.billingSigningKey()
	if err != nil {
		return "", err
	}
	oid, ok := org.FromContext(c.R.Context())
	if !ok {
		return "", &core.Error{Status: 500, Msg: "org context missing"}
	}
	var slug, email string
	if err := s.Svc.DB.QueryRow(c.R.Context(), `select slug from flutics.orgs where id = $1`, oid.String()).Scan(&slug); err != nil {
		return "", err
	}
	if err := s.Svc.DB.QueryRow(c.R.Context(), `select email from flutics.users where id = $1`, c.P.UserID).Scan(&email); err != nil {
		return "", err
	}
	iss := s.Svc.Cfg.PublicURL
	if s.Svc.Cfg.Cell.Mode && s.Svc.Cfg.Cell.BaseDomain != "" {
		iss = "https://" + slug + "." + s.Svc.Cfg.Cell.BaseDomain
	}
	aud := strings.TrimSpace(s.Svc.Cfg.Cell.CPIssuer)
	if aud == "" {
		aud = strings.TrimRight(s.cpOrgOrigin(), "/")
	}
	claims := cell.OrgUserAssertionClaims{
		Iss:    iss,
		Aud:    aud,
		Sub:    c.P.UserID,
		Email:  email,
		Org:    slug,
		OrgID:  oid.String(),
		CellID: kid,
		Perms:  perms,
		Jti:    uuid.New().String(),
	}
	return cell.SignOrgUserAssertion(kid, key, claims)
}

func (s *Server) getOrgBilling(c *Ctx) error {
	if err := s.requireManagedBilling(c); err != nil {
		return err
	}
	tok, err := s.mintBillingAssertion(c, []string{rbac.BillingView})
	if err != nil {
		return err
	}
	oid, _ := org.FromContext(c.R.Context())
	var slug string
	if err := s.Svc.DB.QueryRow(c.R.Context(), `select slug from flutics.orgs where id = $1`, oid.String()).Scan(&slug); err != nil {
		return err
	}
	cli := &cpbilling.Client{Origin: s.cpOrgOrigin()}
	sum, status, err := cli.Get(c.R.Context(), slug, tok)
	if err != nil {
		if status == 404 {
			return &core.Error{Status: 404, Msg: "billing not found"}
		}
		if status >= 400 && status < 500 {
			return &core.Error{Status: 502, Msg: "control plane rejected billing request"}
		}
		return &core.Error{Status: 502, Msg: err.Error()}
	}
	return c.OK(sum)
}

func (s *Server) patchOrgBilling(c *Ctx) error {
	if err := s.requireManagedBilling(c); err != nil {
		return err
	}
	var in struct {
		PlanName *string `json:"plan_name"`
		Notes    *string `json:"notes"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	body := map[string]any{}
	if in.PlanName != nil {
		body["plan_name"] = strings.TrimSpace(*in.PlanName)
	}
	if in.Notes != nil {
		body["notes"] = strings.TrimSpace(*in.Notes)
	}
	if len(body) == 0 {
		return &core.Error{Status: 400, Msg: "no fields to update"}
	}
	tok, err := s.mintBillingAssertion(c, []string{rbac.BillingManage})
	if err != nil {
		return err
	}
	oid, _ := org.FromContext(c.R.Context())
	var slug string
	if err := s.Svc.DB.QueryRow(c.R.Context(), `select slug from flutics.orgs where id = $1`, oid.String()).Scan(&slug); err != nil {
		return err
	}
	cli := &cpbilling.Client{Origin: s.cpOrgOrigin()}
	sum, status, err := cli.Patch(c.R.Context(), slug, tok, body)
	if err != nil {
		if status >= 400 && status < 500 {
			return &core.Error{Status: 502, Msg: "control plane rejected billing update"}
		}
		return &core.Error{Status: 502, Msg: err.Error()}
	}
	return c.OK(sum)
}
