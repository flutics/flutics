package server

import (
	"fmt"
	"sort"
	"strings"

	"github.com/flutics/flutics/internal/configfile"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

type applyConfigRequest struct {
	YAML   string            `json:"yaml"`
	DryRun bool              `json:"dry_run"`
	Env    map[string]string `json:"env,omitempty"`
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
	doc.FilterApplyEnv(in.Env)
	if err := s.checkConfigPermissions(c, doc); err != nil {
		return err
	}
	res, err := s.Svc.ApplyWorkspaceConfig(c.R.Context(), c.WS.ID, c.P.UserID, doc, in.DryRun)
	if err != nil {
		return err
	}
	return c.OK(res)
}

// checkConfigPermissions refuses an apply that the caller could not perform
// through the individual routes. `apply` is not a permission-laundering path:
// roles need workspaces:update (as POST/PATCH /roles do), groups need
// groups:create or groups:update, and no granted or assigned role may carry a
// permission the caller does not hold.
func (s *Server) checkConfigPermissions(c *Ctx, doc *configfile.Document) error {
	if (len(doc.Roles) > 0 || doc.Settings != nil || len(doc.Connections) > 0) && !c.Perms.Has(rbac.WorkspacesUpdate) {
		return &core.Error{Status: 403, Msg: "missing permission " + rbac.WorkspacesUpdate}
	}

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

	// A group the file only mentions needs no group permission.
	unchanged := s.Svc.UnchangedGroups(c.R.Context(), c.WS.ID, doc)
	var changing []configfile.Group
	for _, g := range doc.Groups {
		if !unchanged[g.Name] {
			changing = append(changing, g)
		}
	}
	if len(changing) == 0 {
		return nil
	}

	groups, err := s.Svc.ListGroups(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	bySlug := map[string]*core.Group{}
	for _, g := range groups {
		bySlug[g.Slug] = g
		bySlug[strings.ToLower(g.Name)] = g
	}
	for _, g := range changing {
		cur := bySlug[core.Slugify(g.Name)]
		if cur == nil {
			cur = bySlug[strings.ToLower(g.Name)]
		}
		if cur != nil {
			if !c.Perms.Has(rbac.GroupsUpdate) {
				return &core.Error{Status: 403, Msg: "missing permission " + rbac.GroupsUpdate}
			}
			// Changing membership of a group that already carries a role the
			// caller cannot assign would be an escalation: the route guards this
			// with checkGroupRoles.
			if err := s.checkGroupRoles(c, cur); err != nil {
				return err
			}
			continue
		}
		if !c.Perms.Has(rbac.GroupsCreate) {
			return &core.Error{Status: 403, Msg: "missing permission " + rbac.GroupsCreate}
		}
		// POST /groups also needs groups:update to create a group with roles.
		if len(g.Roles) > 0 && !c.Perms.Has(rbac.GroupsUpdate) {
			return &core.Error{Status: 403, Msg: "missing permission " + rbac.GroupsUpdate}
		}
	}

	roles, err := s.Svc.ListRoles(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	byName := map[string]*core.Role{}
	for _, r := range roles {
		byName[strings.ToLower(r.Name)] = r
	}
	for _, g := range changing {
		for _, name := range g.Roles {
			// The stored role wins: apply never changes an existing role, and the
			// file may list it by name only, without its permissions.
			key := strings.ToLower(name)
			perms, ok := fileRoles[key]
			if r := byName[key]; r != nil {
				perms = r.Permissions
			} else if !ok {
				return &core.Error{Status: 422, Msg: "unknown role " + name}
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
		return &core.Error{Status: 400, Msg: "instance config accepts only apiVersion, branding and identity"}
	}
	doc.FilterApplyEnv(in.Env)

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
	identityChanges, identityWarnings, err := s.Svc.PlanInstanceIdentity(c.R.Context(), doc)
	if err != nil {
		return err
	}
	changes = append(changes, identityChanges...)
	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].Kind != changes[j].Kind {
			return changes[i].Kind < changes[j].Kind
		}
		return changes[i].Name < changes[j].Name
	})
	res := &core.ApplyResult{OK: true, DryRun: in.DryRun, Changes: changes, Warnings: identityWarnings}
	if in.DryRun || len(changes) == 0 {
		return c.OK(res)
	}
	if doc.Branding != nil {
		if _, err := s.Svc.UpdateInstanceBranding(c.R.Context(), c.P.UserID, next); err != nil {
			return err
		}
	}
	if _, err := s.Svc.ApplyInstanceIdentity(c.R.Context(), c.P.UserID, doc, false); err != nil {
		return err
	}
	// A changed issuer or client must not keep serving the cached discovery,
	// including workspace fallbacks that resolved to the instance provider.
	s.oidc.clear()
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "config.apply.instance", "", map[string]any{"changes": len(changes), "dry_run": in.DryRun})
	return c.OK(res)
}
