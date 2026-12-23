package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpadmin"
	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ---- users ----

func (s *Server) listUsers(c *Ctx) error {
	us, err := s.Svc.ListMembers(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(usersForCaller(c, us))
}

// addUser adds an existing org user to the workspace, or creates a local user.
func (s *Server) addUser(c *Ctx) error {
	var in struct {
		Email    string   `json:"email"`
		Name     string   `json:"name"`
		Password string   `json:"password"`
		Roles    []string `json:"roles"`
		Groups   []string `json:"groups"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	if err := s.checkAssignable(c, in.Roles); err != nil {
		return err
	}
	for _, gid := range in.Groups {
		g, err := s.Svc.GetGroup(ctx, c.WS.ID, gid)
		if err != nil {
			return err
		}
		if err := s.checkGroupRoles(c, g); err != nil {
			return err
		}
	}
	cellMode := s.Svc.Cfg.Cell.Mode
	if cellMode && strings.TrimSpace(in.Password) != "" {
		return &core.Error{Status: 400, Msg: "passwords are not used for hosted orgs; an enrollment link is issued instead"}
	}
	created := false
	alreadyMember := false
	u, err := s.Svc.FindUserByEmail(ctx, in.Email)
	if err != nil {
		source := "local"
		if cellMode {
			source = "invite"
		}
		u, err = s.Svc.CreateUser(ctx, c.WS.OrgID, in.Email, strings.TrimSpace(in.Name), in.Password, source, nil)
		if err != nil {
			return err
		}
		created = true
	} else if u.OrgID != c.WS.OrgID {
		return &core.Error{Status: 409, Msg: "a user with this email already exists"}
	} else {
		alreadyMember = s.Svc.IsMember(ctx, c.WS.ID, u.ID)
	}
	if cellMode {
		oid, err := org.ParseID(c.WS.OrgID)
		if err != nil {
			return err
		}
		if err := s.Svc.EnsureOrgMember(ctx, oid, u.ID, "member"); err != nil {
			return err
		}
	}
	if err := s.Svc.AddMember(ctx, c.WS.ID, u.ID, "local"); err != nil {
		return err
	}
	roles := in.Roles
	// A re-add of an existing member must not reset their roles to Member.
	if len(roles) == 0 && len(in.Groups) == 0 && !alreadyMember {
		roles = []string{s.Svc.BuiltinRoleID(ctx, "Member")}
	}
	if len(roles) > 0 {
		if err := s.Svc.SetSubjectRoles(ctx, c.WS.ID, "user", u.ID, roles); err != nil {
			return err
		}
	}
	for _, gid := range in.Groups {
		g, err := s.Svc.GetGroup(ctx, c.WS.ID, gid)
		if err != nil {
			return err
		}
		if err := s.checkGroupRoles(c, g); err != nil {
			return err
		}
		if err := s.Svc.AddGroupMember(ctx, c.WS.ID, g.ID, u.ID); err != nil {
			return err
		}
	}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "user.add", u.Email, nil)

	steps := map[string]string{
		"local_member": "ok",
		"role":         "ok",
	}
	if len(roles) == 0 && len(in.Groups) == 0 {
		steps["role"] = "skipped"
	}
	for _, m := range mustMembers(s.Svc.ListMembers(ctx, c.WS.ID)) {
		if m.ID == u.ID {
			u = m
			break
		}
	}
	out := map[string]any{
		"id": u.ID, "email": u.Email, "name": u.Name, "kind": u.Kind, "status": u.Status, "source": u.Source,
		"created_at": u.CreatedAt, "groups": u.Groups, "roles": u.Roles,
		"added": true,
		"steps": steps,
	}
	var warnings []string
	if cellMode && (created || cellUserNeedsCPEnrollment(u)) {
		ro, ok := core.RequestOrgFrom(c.R.Context())
		if !ok {
			steps["control_plane"] = "failed"
			warnings = append(warnings, "User added, but enrollment could not run (org context missing). Try again.")
		} else {
			link, cpSteps, cpWarn := s.cellCPInviteAfterAdd(ctx, string(ro.Slug), in.Email, u, created)
			for k, v := range cpSteps {
				steps[k] = v
			}
			if link != "" {
				out["enrollment_url"] = link
			}
			warnings = append(warnings, cpWarn...)
		}
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	return c.JSON(addUserHTTPStatus(created, alreadyMember, warnings), out)
}

func mustMembers(us []*core.User, err error) []*core.User {
	if err != nil {
		return nil
	}
	return us
}

func addUserHTTPStatus(created, alreadyMember bool, warnings []string) int {
	if len(warnings) > 0 {
		return http.StatusMultiStatus
	}
	if alreadyMember && !created {
		return http.StatusOK
	}
	return http.StatusCreated
}

// ponytail: workspace membership is not rolled back when control-plane enrollment fails; re-POST is idempotent.
func (s *Server) cellCPInviteAfterAdd(ctx context.Context, orgSlug, email string, u *core.User, created bool) (link string, steps map[string]string, warnings []string) {
	steps = map[string]string{"control_plane": "skipped"}
	if !(created || cellUserNeedsCPEnrollment(u)) {
		return "", steps, nil
	}
	cfg := s.Svc.Cfg.Cell
	link, status, cpErr := cpadmin.InviteMember(ctx, cfg.CPAdminOrigin, cfg.CPAdminToken, orgSlug, email)
	if cpErr != nil {
		steps["control_plane"] = "failed"
		if errors.Is(cpErr, context.Canceled) || errors.Is(cpErr, context.DeadlineExceeded) {
			warnings = append(warnings, "User added, but the enrollment request was interrupted. Try again to copy a link.")
		} else {
			warnings = append(warnings, cpInviteWarning(status, cpErr))
		}
		return "", steps, warnings
	}
	if strings.TrimSpace(link) == "" {
		steps["control_plane"] = "failed"
		warnings = append(warnings, "User added, but the control plane returned no enrollment link. Try again.")
		return "", steps, warnings
	}
	steps["control_plane"] = "ok"
	return link, steps, nil
}

func cpInviteWarning(status int, err error) string {
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		msg = "could not issue enrollment link"
	}
	switch {
	case status == 0 && strings.Contains(msg, "not configured"):
		return "User added, but enrollment is not configured on this cell. Set FLUTICS_CP_ADMIN_ORIGIN and FLUTICS_CP_ADMIN_TOKEN, then copy an enrollment link."
	case status == 401 || status == 403:
		return "User added, but the control plane rejected the admin token. Check FLUTICS_CP_ADMIN_TOKEN."
	case status == 404:
		return "User added, but this organization is not registered on the control plane."
	case status == 502, status == 503, status == 504:
		return "User added, but the control plane did not respond. Try again to copy an enrollment link."
	default:
		return "User added, but the enrollment link could not be issued (" + msg + "). Try again to copy a link."
	}
}

// cellUserNeedsCPEnrollment is true for invite-sourced users not yet linked via cloud handoff.
func cellUserNeedsCPEnrollment(u *core.User) bool {
	if u == nil || u.Source != "invite" {
		return false
	}
	return u.ExternalID == nil || strings.TrimSpace(*u.ExternalID) == ""
}

func (s *Server) memberParam(c *Ctx) (*core.User, error) {
	u, err := s.Svc.GetUser(c.R.Context(), c.Param("id"))
	if err != nil || !s.Svc.IsMember(c.R.Context(), c.WS.ID, u.ID) {
		return nil, core.ErrNotFound
	}
	return u, nil
}

func (s *Server) updateUser(c *Ctx) error {
	var in struct {
		Name   *string `json:"name"`
		Status *string `json:"status"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	u, err := s.memberParam(c)
	if err != nil {
		return err
	}
	ctx := c.R.Context()
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		if _, err := s.Svc.DB.Exec(ctx, `update flutics.users set name = $2 where id = $1`, u.ID, strings.TrimSpace(*in.Name)); err != nil {
			return err
		}
	}
	if in.Status != nil {
		if u.ID == c.P.UserID {
			return &core.Error{Status: 400, Msg: "you cannot change your own status"}
		}
		if u.Source == "scim" {
			return &core.Error{Status: 409, Msg: "this user is managed by your identity provider"}
		}
		if err := s.Svc.SetUserStatus(ctx, u.ID, *in.Status); err != nil {
			return err
		}
		s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "user."+*in.Status, u.Email, nil)
	}
	u, _ = s.Svc.GetUser(ctx, u.ID)
	return c.OK(u)
}

// checkAssignable prevents privilege escalation: callers may only hand out roles
// whose permissions they hold themselves.
func (s *Server) checkAssignable(c *Ctx, roleIDs []string) error {
	if len(roleIDs) == 0 {
		return nil
	}
	roles, err := s.Svc.ListRoles(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	byID := map[string]*core.Role{}
	for _, r := range roles {
		byID[r.ID] = r
	}
	for _, id := range roleIDs {
		r := byID[id]
		if r == nil {
			return &core.Error{Status: 400, Msg: "unknown role " + id}
		}
		for _, p := range r.Permissions {
			if !c.Perms.Has(p) {
				return &core.Error{Status: 403, Msg: "you cannot assign the " + r.Name + " role"}
			}
		}
	}
	return nil
}

func (s *Server) setUserRoles(c *Ctx) error {
	var in struct {
		Roles []string `json:"roles"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	u, err := s.memberParam(c)
	if err != nil {
		return err
	}
	if err := s.checkAssignable(c, in.Roles); err != nil {
		return err
	}
	ctx := c.R.Context()
	rolesBefore, _ := s.memberRoleGroupNames(ctx, c.WS.ID, u.ID)
	if err := s.Svc.SetSubjectRoles(ctx, c.WS.ID, "user", u.ID, in.Roles); err != nil {
		return err
	}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "user.roles", u.Email, map[string]any{
		"from": rolesBefore,
		"to":   s.roleIDsToNames(ctx, c.WS.ID, in.Roles),
	})
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) removeUser(c *Ctx) error {
	u, err := s.memberParam(c)
	if err != nil {
		return err
	}
	if u.ID == c.P.UserID {
		return &core.Error{Status: 400, Msg: "you cannot remove yourself"}
	}
	ctx := c.R.Context()
	rolesBefore, groupsBefore := s.memberRoleGroupNames(ctx, c.WS.ID, u.ID)
	if err := s.Svc.RemoveMember(ctx, c.WS.ID, u.ID); err != nil {
		return err
	}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "user.remove", u.Email, map[string]any{
		"roles_before":  rolesBefore,
		"groups_before": groupsBefore,
	})
	return c.OK(map[string]any{"ok": true})
}

// checkMembers requires every user to already be a workspace member.
func (s *Server) checkMembers(c *Ctx, ids []string) error {
	for _, id := range ids {
		if !s.Svc.IsMember(c.R.Context(), c.WS.ID, id) {
			return &core.Error{Status: 400, Msg: "user " + id + " is not a member of this workspace"}
		}
	}
	return nil
}

// checkGroupRoles stops callers from joining people to groups that carry more
// privileges than they hold.
func (s *Server) checkGroupRoles(c *Ctx, g *core.Group) error {
	ids := []string{}
	for _, r := range g.Roles {
		ids = append(ids, r.ID)
	}
	return s.checkAssignable(c, ids)
}

// ---- groups ----

func (s *Server) listGroups(c *Ctx) error {
	gs, err := s.Svc.ListGroups(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(groupsForCaller(c, gs))
}

func (s *Server) createGroup(c *Ctx) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Members     []string `json:"members"`
		Roles       []string `json:"roles"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	if len(in.Roles) > 0 {
		if !c.Perms.Has(rbac.GroupsUpdate) {
			return &core.Error{Status: 403, Msg: "missing permission " + rbac.GroupsUpdate}
		}
		if err := s.checkAssignable(c, in.Roles); err != nil {
			return err
		}
	}
	if err := s.checkMembers(c, in.Members); err != nil {
		return err
	}
	g, err := s.Svc.CreateGroup(ctx, c.WS.ID, in.Name, in.Description, "local", nil)
	if err != nil {
		return err
	}
	if len(in.Members) > 0 {
		if err := s.Svc.SetGroupMembers(ctx, c.WS.ID, g.ID, in.Members); err != nil {
			return err
		}
		s.auditGroupMemberChanges(ctx, c.WS.ID, c.P.UserID, g, in.Members)
	}
	if len(in.Roles) > 0 {
		if err := s.Svc.SetSubjectRoles(ctx, c.WS.ID, "group", g.ID, in.Roles); err != nil {
			return err
		}
	}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "group.create", g.Name, nil)
	g, _ = s.Svc.GetGroup(ctx, c.WS.ID, g.ID)
	if !c.Perms.Has(rbac.GroupsUpdate) {
		g.Apps = nil // app names are for groups:update callers, as in listGroups
	}
	return c.JSON(201, g)
}

func (s *Server) updateGroup(c *Ctx) error {
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	g, err := s.Svc.GetGroup(c.R.Context(), c.WS.ID, c.Param("id"))
	if err != nil {
		return err
	}
	if g.Source == "scim" && in.Name != nil {
		return &core.Error{Status: 409, Msg: "this group is managed by your identity provider"}
	}
	if err := s.Svc.UpdateGroup(c.R.Context(), c.WS.ID, g.ID, in.Name, in.Description); err != nil {
		return err
	}
	g, _ = s.Svc.GetGroup(c.R.Context(), c.WS.ID, g.ID)
	return c.OK(g)
}

func (s *Server) setGroupMembers(c *Ctx) error {
	var in struct {
		Members []string `json:"members"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	g, err := s.Svc.GetGroup(c.R.Context(), c.WS.ID, c.Param("id"))
	if err != nil {
		return err
	}
	if g.Source == "scim" {
		return &core.Error{Status: 409, Msg: "membership of this group is managed by your identity provider"}
	}
	if err := s.checkMembers(c, in.Members); err != nil {
		return err
	}
	if err := s.checkGroupRoles(c, g); err != nil {
		return err
	}
	if err := s.Svc.SetGroupMembers(c.R.Context(), c.WS.ID, g.ID, in.Members); err != nil {
		return err
	}
	s.auditGroupMemberChanges(c.R.Context(), c.WS.ID, c.P.UserID, g, in.Members)
	g, _ = s.Svc.GetGroup(c.R.Context(), c.WS.ID, g.ID)
	return c.OK(g)
}

func (s *Server) setGroupRoles(c *Ctx) error {
	var in struct {
		Roles []string `json:"roles"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	g, err := s.Svc.GetGroup(c.R.Context(), c.WS.ID, c.Param("id"))
	if err != nil {
		return err
	}
	if err := s.checkAssignable(c, in.Roles); err != nil {
		return err
	}
	ctx := c.R.Context()
	from := roleRefNames(g.Roles)
	if err := s.Svc.SetSubjectRoles(ctx, c.WS.ID, "group", g.ID, in.Roles); err != nil {
		return err
	}
	s.Svc.Audit(ctx, c.WS.ID, c.P.UserID, "", "group.roles", g.Name, map[string]any{
		"from": from,
		"to":   s.roleIDsToNames(ctx, c.WS.ID, in.Roles),
	})
	g, _ = s.Svc.GetGroup(ctx, c.WS.ID, g.ID)
	return c.OK(g)
}

func (s *Server) deleteGroup(c *Ctx) error {
	g, err := s.Svc.GetGroup(c.R.Context(), c.WS.ID, c.Param("id"))
	if err != nil {
		return err
	}
	if g.Source == "scim" {
		return &core.Error{Status: 409, Msg: "this group is managed by your identity provider"}
	}
	if err := s.Svc.DeleteGroup(c.R.Context(), c.WS.ID, g.ID); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "group.delete", g.Name, nil)
	return c.OK(map[string]any{"ok": true})
}

// ---- roles ----

func (s *Server) listRoles(c *Ctx) error {
	rs, err := s.Svc.ListRoles(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(rolesForCaller(c, rs))
}

func (s *Server) permsWithin(c *Ctx, perms []string) error {
	for _, p := range perms {
		if !c.Perms.Has(p) {
			return &core.Error{Status: 403, Msg: "you cannot grant " + p}
		}
	}
	return nil
}

func (s *Server) createRole(c *Ctx) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.permsWithin(c, in.Permissions); err != nil {
		return err
	}
	id, err := s.Svc.CreateRole(c.R.Context(), c.WS.ID, in.Name, in.Description, in.Permissions)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "role.create", in.Name, map[string]any{"permissions": in.Permissions})
	return c.JSON(201, map[string]any{"id": id})
}

func (s *Server) updateRole(c *Ctx) error {
	var in struct {
		Name        *string  `json:"name"`
		Description *string  `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.permsWithin(c, in.Permissions); err != nil {
		return err
	}
	if err := s.Svc.UpdateRole(c.R.Context(), c.WS.ID, c.Param("id"), in.Name, in.Description, in.Permissions); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "role.update", c.Param("id"), map[string]any{"permissions": in.Permissions})
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) deleteRole(c *Ctx) error {
	if err := s.Svc.DeleteRole(c.R.Context(), c.WS.ID, c.Param("id")); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "role.delete", c.Param("id"), nil)
	return c.OK(map[string]any{"ok": true})
}

// ---- SSO / SCIM config ----

func (s *Server) getSSO(c *Ctx) error {
	cfg, err := s.Svc.GetIdP(c.R.Context(), c.WS.ID, false)
	if err != nil {
		return err
	}
	toks, err := s.Svc.ListSCIMTokens(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	origin := requestOrigin(s, c.R)
	return c.OK(map[string]any{
		"oidc": cfg, "redirect_uri": origin + ssoBasePath(c.R) + "/callback", "login_url": origin + ssoBasePath(c.R) + "/" + c.WS.Slug + "/login",
		"scim_base_url": origin + scimBasePath(c.R), "scim_tokens": toks,
	})
}

func (s *Server) putSSO(c *Ctx) error {
	var in core.IdPConfig
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.PutIdP(c.R.Context(), c.WS.ID, &in); err != nil {
		return err
	}
	s.oidc.forget(c.WS.ID)
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "sso.update", in.Issuer, map[string]any{"enabled": in.Enabled, "groups_claim": in.GroupsClaim})
	return s.getSSO(c)
}

func (s *Server) getDirectorySync(c *Ctx) error {
	cfg, err := s.Svc.GetDirectorySync(c.R.Context(), c.WS.ID, false)
	if err != nil {
		return err
	}
	return c.OK(cfg)
}

func (s *Server) putDirectorySync(c *Ctx) error {
	var in core.DirectorySyncConfig
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.PutDirectorySync(c.R.Context(), c.WS.ID, &in); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "directory_sync.update", in.Customer, map[string]any{"enabled": in.Enabled})
	return s.getDirectorySync(c)
}

func (s *Server) runDirectorySync(c *Ctx) error {
	var in struct {
		Force bool `json:"force"`
	}
	_ = c.Bind(&in)
	var runErr error
	ok, err := db.TryWithLock(c.R.Context(), s.Svc.DB, db.LockDirectorySync, func(*pgxpool.Conn) error {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(c.R.Context()), core.GoogleDirectoryRunTimeout())
		defer cancel()
		runErr = s.Svc.RunGoogleDirectorySync(runCtx, c.WS.ID, in.Force)
		return runErr
	})
	if err != nil {
		return err
	}
	if !ok {
		return &core.Error{Status: 409, Msg: "directory sync is already running"}
	}
	if runErr != nil {
		return runErr
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "directory_sync.run", c.WS.Slug, map[string]any{"force": in.Force})
	return s.getDirectorySync(c)
}

func (s *Server) listSCIMTokens(c *Ctx) error {
	toks, err := s.Svc.ListSCIMTokens(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(toks)
}

func (s *Server) createSCIMToken(c *Ctx) error {
	var in struct {
		ExpiresInDays int `json:"expires_in_days"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	raw, err := s.Svc.CreateSCIMToken(c.R.Context(), c.WS.ID, c.P.UserID, in.ExpiresInDays)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "scim.token.create", "", nil)
	return c.JSON(201, map[string]any{"token": raw, "scim_base_url": requestOrigin(s, c.R) + scimBasePath(c.R)})
}

func (s *Server) revokeSCIMToken(c *Ctx) error {
	id := c.Param("id")
	if err := s.Svc.RevokeSCIMToken(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "scim.token.revoke", id, nil)
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) listServiceTokens(c *Ctx) error {
	tokens, err := s.Svc.ListServiceTokens(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(tokens)
}

func (s *Server) createServiceToken(c *Ctx) error {
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	raw, token, err := s.Svc.CreateServiceToken(c.R.Context(), c.WS.ID, c.P.UserID, in.Name, in.Scopes)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"token": raw, "service_token": token})
}

func (s *Server) revokeServiceToken(c *Ctx) error {
	if err := s.Svc.RevokeServiceToken(c.R.Context(), c.WS.ID, c.P.UserID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

// Instance service tokens are not bound to a workspace: one CI token can plan
// and apply infra for every environment.
func (s *Server) listInstanceServiceTokens(c *Ctx) error {
	tokens, err := s.Svc.ListServiceTokens(c.R.Context(), "")
	if err != nil {
		return err
	}
	return c.OK(tokens)
}

func (s *Server) createInstanceServiceToken(c *Ctx) error {
	var in struct {
		Name   string   `json:"name"`
		Scopes []string `json:"scopes"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	raw, token, err := s.Svc.CreateServiceToken(c.R.Context(), "", c.P.UserID, in.Name, in.Scopes)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"token": raw, "service_token": token})
}

func (s *Server) revokeInstanceServiceToken(c *Ctx) error {
	if err := s.Svc.RevokeServiceToken(c.R.Context(), "", c.P.UserID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func roleRefNames(refs []core.Ref) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Name
	}
	return out
}

func (s *Server) roleIDsToNames(ctx context.Context, wsID string, roleIDs []string) []string {
	if len(roleIDs) == 0 {
		return []string{}
	}
	roles, err := s.Svc.ListRoles(ctx, wsID)
	if err != nil {
		return nil
	}
	byID := map[string]string{}
	for _, r := range roles {
		byID[r.ID] = r.Name
	}
	out := make([]string, 0, len(roleIDs))
	for _, id := range roleIDs {
		if n := byID[id]; n != "" {
			out = append(out, n)
		}
	}
	return out
}

func (s *Server) memberRoleGroupNames(ctx context.Context, wsID, userID string) (roles, groups []string) {
	members, err := s.Svc.ListMembers(ctx, wsID)
	if err != nil {
		return nil, nil
	}
	for _, m := range members {
		if m.ID != userID {
			continue
		}
		return roleRefNames(m.Roles), roleRefNames(m.Groups)
	}
	return []string{}, []string{}
}

func (s *Server) auditGroupMemberChanges(ctx context.Context, wsID, actorID string, g *core.Group, want []string) {
	before := map[string]bool{}
	for _, m := range g.Members {
		before[m.ID] = true
	}
	after := map[string]bool{}
	for _, id := range want {
		after[id] = true
	}
	for id := range after {
		if before[id] {
			continue
		}
		target := id
		if u, err := s.Svc.GetUser(ctx, id); err == nil {
			target = u.Email
		}
		s.Svc.Audit(ctx, wsID, actorID, "", "group.member.add", target, map[string]any{"group": g.Name})
	}
	for id := range before {
		if after[id] {
			continue
		}
		target := id
		if u, err := s.Svc.GetUser(ctx, id); err == nil {
			target = u.Email
		}
		s.Svc.Audit(ctx, wsID, actorID, "", "group.member.remove", target, map[string]any{"group": g.Name})
	}
}
