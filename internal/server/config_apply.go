package server

import (
	"fmt"
	"sort"
	"strings"

	"github.com/meadow-platform/meadow/internal/configfile"
	"github.com/meadow-platform/meadow/internal/core"
)

type applyConfigRequest struct {
	YAML   string `json:"yaml"`
	DryRun bool   `json:"dry_run"`
}

func (s *Server) applyWorkspaceConfig(c *Ctx) error {
	var in applyConfigRequest
	if err := c.Bind(&in); err != nil {
		return err
	}
	doc, err := configfile.Parse([]byte(in.YAML))
	if err != nil {
		return &core.Error{Status: 400, Msg: err.Error()}
	}
	if doc.Workspace != "" && doc.Workspace != c.WS.Slug {
		return &core.Error{Status: 422, Msg: fmt.Sprintf("configured workspace %s does not match %s", doc.Workspace, c.WS.Slug)}
	}
	if err := s.checkConfigAssignable(c, doc); err != nil {
		return err
	}
	res, err := s.Svc.ApplyWorkspaceConfig(c.R.Context(), c.WS.ID, c.P.UserID, doc, in.DryRun)
	if err != nil {
		return err
	}
	return c.OK(res)
}

func (s *Server) checkConfigAssignable(c *Ctx, doc *configfile.Document) error {
	fileRoles := map[string][]string{}
	for _, r := range doc.Roles {
		for _, p := range r.Permissions {
			if !c.Perms.Has(p) {
				return &core.Error{Status: 403, Msg: "you cannot grant " + p}
			}
		}
		fileRoles[strings.ToLower(r.Name)] = r.Permissions
	}
	if len(doc.Groups) == 0 {
		return nil
	}
	roles, err := s.Svc.ListRoles(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	byName := map[string]*core.Role{}
	for _, r := range roles {
		byName[strings.ToLower(r.Name)] = r
	}
	for _, g := range doc.Groups {
		for _, name := range g.Roles {
			key := strings.ToLower(name)
			perms, ok := fileRoles[key]
			if !ok {
				if r := byName[key]; r != nil {
					perms = r.Permissions
				} else {
					continue
				}
			}
			for _, p := range perms {
				if !c.Perms.Has(p) {
					return &core.Error{Status: 403, Msg: "you cannot assign the " + name + " role"}
				}
			}
		}
	}
	return nil
}

func (s *Server) applyInstanceConfig(c *Ctx) error {
	var in applyConfigRequest
	if err := c.Bind(&in); err != nil {
		return err
	}
	doc, err := configfile.Parse([]byte(in.YAML))
	if err != nil {
		return &core.Error{Status: 400, Msg: err.Error()}
	}
	if len(doc.Roles) > 0 || len(doc.Groups) > 0 || doc.Settings != nil || len(doc.Connections) > 0 || doc.Workspace != "" {
		return &core.Error{Status: 400, Msg: "instance config accepts only apiVersion and branding"}
	}

	cur, err := s.Svc.GetInstanceBranding(c.R.Context())
	if err != nil {
		return err
	}
	next := cur
	changes := []core.Change{}
	if doc.Branding != nil {
		if v := doc.Branding.CompanyName; v != nil && *v != cur.CompanyName {
			changes = append(changes, core.Change{Kind: "branding", Action: "update", Name: "company_name", Detail: cur.CompanyName + " -> " + *v})
			next.CompanyName = *v
		}
		if v := doc.Branding.PrimaryColor; v != nil && *v != cur.PrimaryColor {
			changes = append(changes, core.Change{Kind: "branding", Action: "update", Name: "primary_color", Detail: cur.PrimaryColor + " -> " + *v})
			next.PrimaryColor = *v
		}
		if v := doc.Branding.PrimaryColorDark; v != nil && *v != cur.PrimaryColorDark {
			changes = append(changes, core.Change{Kind: "branding", Action: "update", Name: "primary_color_dark", Detail: cur.PrimaryColorDark + " -> " + *v})
			next.PrimaryColorDark = *v
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Name < changes[j].Name })
	res := &core.ApplyResult{OK: true, DryRun: in.DryRun, Changes: changes}
	if in.DryRun || len(changes) == 0 {
		return c.OK(res)
	}
	if _, err := s.Svc.UpdateInstanceBranding(c.R.Context(), c.P.UserID, next); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "config.apply.instance", "", map[string]any{"changes": len(changes), "dry_run": in.DryRun})
	return c.OK(res)
}
