package server

import (
	"errors"
	"log/slog"
	"net/url"
	"regexp"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpintegrations"
	"github.com/flutics/flutics/internal/deploys"
	"github.com/flutics/flutics/internal/org"
)

// Deploys is the GitHub repository link service. Its broker is nil unless this
// cell is configured to call the control plane.
func (s *Server) Deploys() *deploys.Service {
	d := &deploys.Service{Core: s.Svc}
	cfg := s.Svc.Cfg.Cell
	if !cfg.Mode || cfg.BaseDomain == "" || cfg.CPIssuer == "" || s.cpOrgOrigin() == "" {
		return d
	}
	// The cell signs broker calls with the same key as org API calls.
	if key, kid, err := s.billingSigningKey(); err == nil {
		d.Broker = &cpintegrations.Client{Origin: s.cpOrgOrigin(), Audience: cfg.CPIssuer, CellID: kid, Key: key}
	}
	return d
}

type githubReq struct {
	d     *deploys.Service
	orgID org.ID
}

func (s *Server) github(c *Ctx) (githubReq, error) {
	g := githubReq{d: s.Deploys()}
	if g.d.Broker == nil {
		return g, &core.Error{Status: 404, Msg: "GitHub integration is not available on this server"}
	}
	var ok bool
	if g.orgID, ok = org.FromContext(c.R.Context()); !ok {
		return g, &core.Error{Status: 500, Msg: "org context missing"}
	}
	return g, nil
}

// githubAdmin is github plus the organization administrator check.
func (s *Server) githubAdmin(c *Ctx) (githubReq, error) {
	g, err := s.github(c)
	if err != nil {
		return g, err
	}
	ok, err := g.d.OrgAdmin(c.R.Context(), g.orgID, c.P.UserID)
	if err == nil && !ok {
		err = &core.Error{Status: 403, Msg: "only an organization administrator can manage GitHub"}
	}
	return g, err
}

func (g githubReq) call(c *Ctx, method, route string, in, out any) error {
	who, err := g.d.Caller(c.R.Context(), g.orgID, c.P.UserID)
	if err != nil {
		return err
	}
	err = g.d.Broker.Do(c.R.Context(), who, cpintegrations.PermManage, method, deploys.Provider, route, in, out)
	if err == nil {
		return nil
	}
	var refused *cpintegrations.Error
	if errors.As(err, &refused) {
		switch refused.Status {
		case 400:
			return &core.Error{Status: 422, Msg: "invalid GitHub account"}
		case 404:
			return &core.Error{Status: 404, Msg: "GitHub account is not connected, or GitHub is not enabled"}
		}
	}
	slog.ErrorContext(c.R.Context(), "github broker request", "route", route, "err", err)
	return &core.Error{Status: 502, Msg: "the control plane could not complete the GitHub request"}
}

type githubAccount struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name"`
}

var githubLogin = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}$`)

func (s *Server) listGitHubAccounts(c *Ctx) error {
	g, err := s.githubAdmin(c)
	if err != nil {
		return err
	}
	var out struct {
		Connections []githubAccount `json:"connections"`
	}
	if err := g.call(c, "GET", "connections", nil, &out); err != nil {
		return err
	}
	if out.Connections == nil {
		out.Connections = []githubAccount{}
	}
	return c.OK(out)
}

func (s *Server) connectGitHub(c *Ctx) error {
	g, err := s.githubAdmin(c)
	if err != nil {
		return err
	}
	var in struct {
		Target string `json:"target"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if !githubLogin.MatchString(in.Target) {
		return &core.Error{Status: 422, Msg: "enter the GitHub user or organization name"}
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := g.call(c, "POST", "connect", in, &out); err != nil {
		return err
	}
	if u, err := url.Parse(out.URL); err != nil || u.Scheme != "https" || u.Host == "" {
		return &core.Error{Status: 502, Msg: "the control plane returned an invalid connect link"}
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "github.connect.start", in.Target, nil)
	return c.OK(out)
}

// disconnectGitHub removes the connection. It does not uninstall the App in
// GitHub; only the account's owner does that, there.
func (s *Server) disconnectGitHub(c *Ctx) error {
	g, err := s.githubAdmin(c)
	if err != nil {
		return err
	}
	var in struct {
		AccountID string `json:"account_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.AccountID == "" {
		return &core.Error{Status: 422, Msg: "account_id is required"}
	}
	if err := g.call(c, "POST", "disconnect", in, nil); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "github.disconnect", in.AccountID, nil)
	return c.OK(map[string]bool{"ok": true})
}

func (s *Server) listRepoLinks(c *Ctx) error {
	g, err := s.github(c)
	if err != nil {
		return err
	}
	links, err := g.d.List(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"links": links})
}

func (s *Server) createRepoLink(c *Ctx) error {
	g, err := s.githubAdmin(c)
	if err != nil {
		return err
	}
	var in deploys.Link
	if err := c.Bind(&in); err != nil {
		return err
	}
	l, err := g.d.Create(c.R.Context(), g.orgID, c.WS.ID, c.P.UserID, in)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "github.link.create", l.AppSlug,
		map[string]any{"repo": l.Repo, "branch": l.Branch, "directory": l.Directory, "account_id": l.AccountID})
	return c.JSON(201, l)
}

func (s *Server) deleteRepoLink(c *Ctx) error {
	g, err := s.github(c)
	if err != nil {
		return err
	}
	if err := g.d.Delete(c.R.Context(), c.WS.ID, c.Param("id")); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "github.link.delete", c.Param("id"), nil)
	return c.OK(map[string]bool{"ok": true})
}
