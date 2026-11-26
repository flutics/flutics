package core

import (
	"context"
	"sort"
	"strings"

	"github.com/flutics/flutics/internal/configfile"
	"github.com/jackc/pgx/v5"
)

// IdP group → workspace + role rules (MDW-106).
//
// The provider reports the groups a person belongs to; a rule says "whoever is
// in group X gets role R in workspace W". Rules are the only thing that may add
// or revoke a binding they created, so a role an admin granted by hand (or a
// group membership an admin made) is never touched.

// IdPGroupMapping is one rule as stored and as exposed by the API.
type IdPGroupMapping struct {
	ID          string `json:"id,omitempty"`
	GroupKey    string `json:"group"`
	ExternalID  string `json:"external_id,omitempty"`
	Workspace   string `json:"workspace"`
	Role        string `json:"role"`
	WorkspaceID string `json:"-"`
	RoleID      string `json:"-"`
	GroupID     string `json:"-"`
}

// SetIdPGroupMembership replaces the OIDC-reported IdP groups for one user and
// re-evaluates the rules. IdP group identifiers are matched by external_id
// first and by display name second, case-insensitively. SCIM keeps its own rows
// in the same table, so whichever protocol spoke last for a protocol wins
// without erasing what the other reported.
func (s *Service) SetIdPGroupMembership(ctx context.Context, userID string, groups []string) (granted, revoked int, err error) {
	return s.setIdPGroupMembership(ctx, userID, "oidc", groups)
}

func (s *Service) setIdPGroupMembership(ctx context.Context, userID, source string, groups []string) (granted, revoked int, err error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return 0, 0, err
	}
	keys := normalizeGroupKeys(groups)
	groupIDs, err := s.upsertIdPGroups(ctx, keys)
	if err != nil {
		return 0, 0, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from flutics.idp_group_members where user_id = $1 and source = $2`, userID, source); err != nil {
		return 0, 0, err
	}
	for _, gid := range groupIDs {
		if _, err := tx.Exec(ctx, `insert into flutics.idp_group_members(group_id, user_id, source, org_id) values ($1,$2,$3,$4)
			on conflict do nothing`, gid, userID, source, oid.String()); err != nil {
			return 0, 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return s.ReconcileIdPRoles(ctx, userID)
}

// ReconcileIdPRoles makes the user's rule-managed bindings match the rules their
// IdP groups currently select, then revokes what no longer applies.
func (s *Service) ReconcileIdPRoles(ctx context.Context, userID string) (granted, revoked int, err error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return 0, 0, err
	}
	type want struct{ mappingID, wsID, roleID string }
	rows, err := s.DB.Query(ctx, `select distinct on (m.workspace_id, m.role_id) m.id::text, m.workspace_id::text, m.role_id::text
		from flutics.idp_group_members gm
		join flutics.idp_group_mappings m on m.group_id = gm.group_id
		where gm.user_id = $1
		order by m.workspace_id, m.role_id, m.id`, userID)
	if err != nil {
		return 0, 0, err
	}
	var wantList []want
	for rows.Next() {
		var w want
		if err := rows.Scan(&w.mappingID, &w.wsID, &w.roleID); err != nil {
			rows.Close()
			return 0, 0, err
		}
		wantList = append(wantList, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	// Existing grants, so a re-run grants nothing twice and keeps the flags that
	// describe who owned the binding first. Keyed by workspace and role: two
	// rules for the same role are one binding, and removing either must not
	// revoke it while the other still selects the person.
	type held struct {
		mappingID                    string
		addedMembership, preexisting bool
	}
	existing := map[[2]string]held{}
	grows, err := s.DB.Query(ctx, `select workspace_id::text, role_id::text, coalesce(mapping_id::text,''), added_membership, binding_preexisting
		from flutics.idp_role_grants where user_id = $1`, userID)
	if err != nil {
		return 0, 0, err
	}
	for grows.Next() {
		var ws, role string
		var h held
		if err := grows.Scan(&ws, &role, &h.mappingID, &h.addedMembership, &h.preexisting); err != nil {
			grows.Close()
			return 0, 0, err
		}
		existing[[2]string{ws, role}] = h
	}
	grows.Close()

	for _, w := range wantList {
		key := [2]string{w.wsID, w.roleID}
		if h, ok := existing[key]; ok {
			if h.preexisting {
				continue
			}
			// The grant row can outlive its binding when an admin removes a
			// rule-managed role by hand. Re-create it: the rule still selects
			// the person, and the next sync is the truth.
			bound, err := s.workspaceUserRoleBindingExists(ctx, s.DB, w.wsID, userID, w.roleID)
			if err != nil {
				return granted, revoked, err
			}
			if bound {
				continue
			}
			if _, err := s.DB.Exec(ctx, `delete from flutics.idp_role_grants
				where user_id = $1 and workspace_id = $2 and role_id = $3`, userID, w.wsID, w.roleID); err != nil {
				return granted, revoked, err
			}
			delete(existing, key)
		}
		role, err := s.getRole(ctx, w.wsID, w.roleID)
		if err != nil || role == nil {
			continue // a deleted workspace or role takes its rules with it
		}
		addedMembership := false
		if !s.IsMember(ctx, w.wsID, userID) {
			if u, err := s.GetUser(ctx, userID); err != nil || u.Kind == "external" {
				continue
			}
			if err := s.AddMember(ctx, w.wsID, userID, "idp"); err != nil {
				return granted, revoked, err
			}
			addedMembership = true
		}
		bound, err := s.workspaceUserRoleBindingExists(ctx, s.DB, w.wsID, userID, w.roleID)
		if err != nil {
			return granted, revoked, err
		}
		if !s.Cfg.WriteAccessGrantsOnly() {
			if _, err := s.DB.Exec(ctx, `insert into flutics.role_bindings(workspace_id, role_id, subject_type, subject_id, org_id)
				values ($1,$2,'user',$3,(select w.org_id from flutics.workspaces w where w.id = $1)) on conflict do nothing`, w.wsID, w.roleID, userID); err != nil {
				return granted, revoked, err
			}
		}
		if s.Cfg.DualWriteAccessGrants() || s.Cfg.WriteAccessGrantsOnly() {
			if err := s.mirrorWorkspaceRoleBinding(ctx, s.DB, w.wsID, "user", userID, w.roleID); err != nil {
				return granted, revoked, err
			}
		}
		if _, err := s.DB.Exec(ctx, `insert into flutics.idp_role_grants(user_id, workspace_id, role_id, org_id, mapping_id, added_membership, binding_preexisting)
			values ($1,$2,$3,$4,$5,$6,$7) on conflict (user_id, workspace_id, role_id) do update
			set mapping_id = excluded.mapping_id`, userID, w.wsID, w.roleID, oid.String(), w.mappingID, addedMembership, bound); err != nil {
			return granted, revoked, err
		}
		granted++
	}

	// Revoke rule-managed bindings whose rule no longer selects this user. A
	// binding the person already held before the rule is left alone, as is the
	// membership when another rule or an admin still needs it.
	wanted := map[[2]string]bool{}
	for _, w := range wantList {
		wanted[[2]string{w.wsID, w.roleID}] = true
	}
	var stale [][2]string // workspace, role
	for key, h := range existing {
		if wanted[key] {
			continue
		}
		if h.preexisting {
			if _, err := s.DB.Exec(ctx, `delete from flutics.idp_role_grants
				where user_id = $1 and workspace_id = $2 and role_id = $3`, userID, key[0], key[1]); err != nil {
				return granted, revoked, err
			}
			continue
		}
		stale = append(stale, key)
	}
	for _, sr := range stale {
		if !s.Cfg.WriteAccessGrantsOnly() {
			if _, err := s.DB.Exec(ctx, `delete from flutics.role_bindings
				where workspace_id = $1 and subject_type = 'user' and subject_id = $2 and role_id = $3`, sr[0], userID, sr[1]); err != nil {
				return granted, revoked, err
			}
		}
		if s.Cfg.DualWriteAccessGrants() || s.Cfg.WriteAccessGrantsOnly() {
			if err := s.deleteWorkspaceRoleBindingGrant(ctx, s.DB, sr[0], "user", userID, sr[1]); err != nil {
				return granted, revoked, err
			}
		}
		if _, err := s.DB.Exec(ctx, `delete from flutics.idp_role_grants
			where user_id = $1 and workspace_id = $2 and role_id = $3`, userID, sr[0], sr[1]); err != nil {
			return granted, revoked, err
		}
		revoked++
	}
	for _, sr := range stale {
		if err := s.dropMembershipIfUnowned(ctx, sr[0], userID); err != nil {
			return granted, revoked, err
		}
	}
	if granted > 0 || revoked > 0 {
		bumped := map[string]bool{}
		for _, w := range wantList {
			bumped[w.wsID] = true
		}
		for _, sr := range stale {
			bumped[sr[0]] = true
		}
		for wsID := range bumped {
			_, _ = s.DB.Exec(ctx, `update flutics.workspaces set grants_epoch = grants_epoch + 1 where id = $1`, wsID)
		}
	}
	return granted, revoked, nil
}

// dropMembershipIfUnowned removes a membership the IdP added once nothing else
// justifies it: no rule grant left, no other role, no group membership.
func (s *Service) dropMembershipIfUnowned(ctx context.Context, wsID, userID string) error {
	var keep bool
	if s.Cfg.WriteAccessGrantsOnly() {
		hasGrant, err := s.workspaceUserHasRoleGrant(ctx, s.DB, wsID, userID)
		if err != nil {
			return err
		}
		var idpGrant bool
		if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.idp_role_grants where workspace_id = $1 and user_id = $2)`,
			wsID, userID).Scan(&idpGrant); err != nil {
			return err
		}
		var inGroup bool
		if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
			where g.workspace_id = $1 and gm.user_id = $2)`, wsID, userID).Scan(&inGroup); err != nil {
			return err
		}
		keep = idpGrant || hasGrant || inGroup
	} else if err := s.DB.QueryRow(ctx, `select
		exists(select 1 from flutics.idp_role_grants where workspace_id = $1 and user_id = $2)
		or exists(select 1 from flutics.role_bindings where workspace_id = $1 and subject_type = 'user' and subject_id = $2)
		or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
		          where g.workspace_id = $1 and gm.user_id = $2)`,
		wsID, userID).Scan(&keep); err != nil {
		return err
	}
	if keep {
		return nil
	}
	var added bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.workspace_members
		where workspace_id = $1 and user_id = $2 and source = 'idp')`, wsID, userID).Scan(&added); err != nil {
		return err
	}
	if !added {
		return nil
	}
	_, err := s.DB.Exec(ctx, `delete from flutics.workspace_members where workspace_id = $1 and user_id = $2 and source = 'idp'`, wsID, userID)
	return err
}

// ClearIdPGroupMembership drops every group the IdP reported for a user, e.g.
// when they are deprovisioned, and revokes what those groups granted.
func (s *Service) ClearIdPGroupMembership(ctx context.Context, userID string) (granted, revoked int, err error) {
	if _, err := s.DB.Exec(ctx, `delete from flutics.idp_group_members where user_id = $1`, userID); err != nil {
		return 0, 0, err
	}
	return s.ReconcileIdPRoles(ctx, userID)
}

// SetSCIMGroupMembers records the IdP groups a SCIM group resource represents:
// the group's externalId (when it has one) and its display name. Rules are then
// applied to everyone in the group.
func (s *Service) SetSCIMGroupMembers(ctx context.Context, groupKey string, userIDs []string) (granted, revoked int, err error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return 0, 0, err
	}
	groupIDs, err := s.upsertIdPGroups(ctx, normalizeGroupKeys([]string{groupKey}))
	if err != nil || len(groupIDs) == 0 {
		return 0, 0, err
	}
	gid := groupIDs[0]
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	// The group's membership is authoritative for everyone this group used to
	// hold, not just for the people in the new list.
	old, err := tx.Query(ctx, `select user_id::text from flutics.idp_group_members where group_id = $1 and source = 'scim'`, gid)
	if err != nil {
		return 0, 0, err
	}
	affected := map[string]bool{}
	for old.Next() {
		var id string
		if err := old.Scan(&id); err != nil {
			old.Close()
			return 0, 0, err
		}
		affected[id] = true
	}
	old.Close()
	if _, err := tx.Exec(ctx, `delete from flutics.idp_group_members where group_id = $1 and source = 'scim'`, gid); err != nil {
		return 0, 0, err
	}
	for _, id := range userIDs {
		if _, err := tx.Exec(ctx, `insert into flutics.idp_group_members(group_id, user_id, source, org_id) values ($1,$2,'scim',$3)
			on conflict do nothing`, gid, id, oid.String()); err != nil {
			return 0, 0, err
		}
		affected[id] = true
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	for id := range affected {
		g, r, err := s.ReconcileIdPRoles(ctx, id)
		granted += g
		revoked += r
		if err != nil {
			return granted, revoked, err
		}
	}
	return granted, revoked, nil
}

// ClearSCIMGroup records that a SCIM group is gone, revoking what it granted.
func (s *Service) ClearSCIMGroup(ctx context.Context, groupKey string) (granted, revoked int, err error) {
	groupIDs, err := s.upsertIdPGroups(ctx, normalizeGroupKeys([]string{groupKey}))
	if err != nil || len(groupIDs) == 0 {
		return 0, 0, err
	}
	gid := groupIDs[0]
	rows, err := s.DB.Query(ctx, `select user_id::text from flutics.idp_group_members where group_id = $1 and source = 'scim'`, gid)
	if err != nil {
		return 0, 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if _, err := s.DB.Exec(ctx, `delete from flutics.idp_group_members where group_id = $1 and source = 'scim'`, gid); err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		g, r, err := s.ReconcileIdPRoles(ctx, id)
		granted += g
		revoked += r
		if err != nil {
			return granted, revoked, err
		}
	}
	return granted, revoked, nil
}

func normalizeGroupKeys(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range in {
		k := strings.TrimSpace(raw)
		if k == "" || seen[strings.ToLower(k)] {
			continue
		}
		seen[strings.ToLower(k)] = true
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// upsertIdPGroups maps IdP group identifiers to rows, creating any it has not
// seen. An identifier that equals another group's external_id wins over a name.
func (s *Service) upsertIdPGroups(ctx context.Context, keys []string) ([]string, error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		var id string
		err := s.DB.QueryRow(ctx, `select id::text from flutics.idp_groups where lower(display_name) = lower($1) or external_id = $1
			order by (external_id = $1) desc nulls last limit 1`, k).Scan(&id)
		if err == nil {
			out = append(out, id)
			continue
		}
		if !noRows(err) {
			return nil, err
		}
		if err := s.DB.QueryRow(ctx, `insert into flutics.idp_groups(org_id, display_name) values ($1,$2) returning id::text`, oid.String(), k).Scan(&id); err != nil {
			if isUnique(err) {
				if err := s.DB.QueryRow(ctx, `select id::text from flutics.idp_groups where lower(display_name) = lower($1)`, k).Scan(&id); err != nil {
					return nil, err
				}
			} else {
				return nil, err
			}
		}
		out = append(out, id)
	}
	return out, nil
}

// ListIdPGroupMappings returns every rule ordered for a stable plan.
func (s *Service) ListIdPGroupMappings(ctx context.Context) ([]IdPGroupMapping, error) {
	rows, err := s.DB.Query(ctx, `select m.id::text, g.display_name, coalesce(g.external_id, ''), w.slug, r.name,
		m.workspace_id::text, m.role_id::text, m.group_id::text
		from flutics.idp_group_mappings m
		join flutics.idp_groups g on g.id = m.group_id
		join flutics.workspaces w on w.id = m.workspace_id
		join flutics.roles r on r.id = m.role_id
		order by lower(g.display_name), w.slug, lower(r.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IdPGroupMapping{}
	for rows.Next() {
		var m IdPGroupMapping
		if err := rows.Scan(&m.ID, &m.GroupKey, &m.ExternalID, &m.Workspace, &m.Role, &m.WorkspaceID, &m.RoleID, &m.GroupID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetIdPGroupMappings makes the rule list exactly this one and re-evaluates
// every affected user, so a rule removed in git takes its grants away. Rules
// that are unchanged keep their row, and with it the id their grants point at.
func (s *Service) SetIdPGroupMappings(ctx context.Context, in []configfile.IdPMapping) (granted, revoked int, err error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return 0, 0, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback(ctx)
	type triple struct{ group, ws, role string }
	keep := map[triple]bool{}
	for _, m := range in {
		var wsID, roleID string
		if err := tx.QueryRow(ctx, `select id::text from flutics.workspaces where slug = $1`, m.Workspace).Scan(&wsID); err != nil {
			if noRows(err) {
				return 0, 0, errf(422, "unknown workspace %q in IdP mapping", m.Workspace)
			}
			return 0, 0, err
		}
		if err := tx.QueryRow(ctx, `select id::text from flutics.roles
			where lower(name) = lower($1) and (workspace_id is null or workspace_id = $2) order by workspace_id nulls last limit 1`,
			m.Role, wsID).Scan(&roleID); err != nil {
			if noRows(err) {
				return 0, 0, errf(422, "unknown role %q in IdP mapping", m.Role)
			}
			return 0, 0, err
		}
		var groupID string
		if err := tx.QueryRow(ctx, `select id::text from flutics.idp_groups where lower(display_name) = lower($1) or external_id = $1
			order by (external_id = $1) desc nulls last limit 1`, m.Group).Scan(&groupID); err != nil {
			if !noRows(err) {
				return 0, 0, err
			}
			if err := tx.QueryRow(ctx, `insert into flutics.idp_groups(org_id, display_name) values ($1,$2) returning id::text`, oid.String(), m.Group).Scan(&groupID); err != nil {
				return 0, 0, err
			}
		}
		if _, err := tx.Exec(ctx, `insert into flutics.idp_group_mappings(group_id, workspace_id, role_id, org_id)
			values ($1,$2,$3,$4) on conflict do nothing`, groupID, wsID, roleID, oid.String()); err != nil {
			return 0, 0, err
		}
		keep[triple{groupID, wsID, roleID}] = true
	}
	// Drop the rules the file no longer lists. Their grants keep a null
	// mapping_id so the reconcile below still sees and revokes them.
	rows, err := tx.Query(ctx, `select group_id::text, workspace_id::text, role_id::text from flutics.idp_group_mappings`)
	if err != nil {
		return 0, 0, err
	}
	var stale [][3]string
	for rows.Next() {
		var g, w, r string
		if err := rows.Scan(&g, &w, &r); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if !keep[triple{g, w, r}] {
			stale = append(stale, [3]string{g, w, r})
		}
	}
	rows.Close()
	for _, st := range stale {
		if _, err := tx.Exec(ctx, `delete from flutics.idp_group_mappings
			where group_id = $1 and workspace_id = $2 and role_id = $3`, st[0], st[1], st[2]); err != nil {
			return 0, 0, err
		}
	}
	if _, err := tx.Exec(ctx, `delete from flutics.idp_groups g where not exists
		(select 1 from flutics.idp_group_mappings m where m.group_id = g.id)
		and not exists (select 1 from flutics.idp_group_members gm where gm.group_id = g.id)`); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return s.ReconcileAllIdPRoles(ctx)
}

// ReconcileAllIdPRoles re-evaluates rules for every user the IdP reported.
func (s *Service) ReconcileAllIdPRoles(ctx context.Context) (granted, revoked int, err error) {
	rows, err := s.DB.Query(ctx, `select distinct user_id::text from flutics.idp_group_members`)
	if err != nil {
		return 0, 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		g, r, err := s.ReconcileIdPRoles(ctx, id)
		granted += g
		revoked += r
		if err != nil {
			return granted, revoked, err
		}
	}
	return granted, revoked, nil
}

func (s *Service) getRole(ctx context.Context, wsID, roleID string) (*Role, error) {
	roles, err := s.ListRoles(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		if r.ID == roleID {
			return r, nil
		}
	}
	return nil, nil
}

// IdPGroup is a directory group as the provider reports it, independent of any
// workspace. Mapping rules turn membership here into workspace roles.
type IdPGroup struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	ExternalID string   `json:"external_id,omitempty"`
	MemberIDs  []string `json:"member_ids"`
}

// ListIdPGroups returns every known directory group with its members.
func (s *Service) ListIdPGroups(ctx context.Context) ([]IdPGroup, error) {
	rows, err := s.DB.Query(ctx, `select g.id::text, g.display_name, coalesce(g.external_id, ''),
		coalesce(array_agg(gm.user_id::text) filter (where gm.user_id is not null), '{}')
		from flutics.idp_groups g left join flutics.idp_group_members gm on gm.group_id = g.id
		group by g.id, g.display_name, g.external_id order by lower(g.display_name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IdPGroup{}
	for rows.Next() {
		var g IdPGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.ExternalID, &g.MemberIDs); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetIdPGroup returns one directory group by id.
func (s *Service) GetIdPGroup(ctx context.Context, id string) (*IdPGroup, error) {
	var g IdPGroup
	err := s.DB.QueryRow(ctx, `select g.id::text, g.display_name, coalesce(g.external_id, ''),
		coalesce((select array_agg(gm.user_id::text) from flutics.idp_group_members gm where gm.group_id = g.id), '{}')
		from flutics.idp_groups g where g.id = $1`, id).Scan(&g.ID, &g.Name, &g.ExternalID, &g.MemberIDs)
	if noRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// CreateIdPGroup records a directory group from SCIM, reusing a row that already
// exists for the same external id or name so rules survive a re-create. A rule
// may have been written against the provider's identifier before the display
// name arrived, so that row is renamed and given the identifier instead of
// leaving two rows that split rules from members.
func (s *Service) CreateIdPGroup(ctx context.Context, name, externalID string) (*IdPGroup, error) {
	name = strings.TrimSpace(name)
	externalID = strings.TrimSpace(externalID)
	if name == "" {
		return nil, errf(400, "displayName is required")
	}
	var id string
	var err error
	if externalID != "" {
		err = s.DB.QueryRow(ctx, `select id::text from flutics.idp_groups
			where external_id = $1 or lower(display_name) = lower($1) or lower(display_name) = lower($2)
			order by (external_id = $1) desc nulls last, (lower(display_name) = lower($2)) desc
			limit 1`, externalID, name).Scan(&id)
	} else {
		err = s.DB.QueryRow(ctx, `select id::text from flutics.idp_groups where lower(display_name) = lower($1)`, name).Scan(&id)
	}
	if noRows(err) {
		oid, oerr := s.OrgID(ctx)
		if oerr != nil {
			return nil, oerr
		}
		if err := s.DB.QueryRow(ctx, `insert into flutics.idp_groups(org_id, display_name, external_id) values ($1, $2, $3)
			returning id::text`, oid.String(), name, nullable(externalID)).Scan(&id); err != nil {
			return nil, err
		}
		return s.GetIdPGroup(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `update flutics.idp_groups set display_name = $2, external_id = coalesce($3, external_id)
		where id = $1`, id, name, nullable(externalID)); err != nil {
		// Another row already owns that name or identifier: fold it into this
		// one so a rule and its members never stay on separate rows.
		var other string
		serr := tx.QueryRow(ctx, `select id::text from flutics.idp_groups
			where id <> $1 and (lower(display_name) = lower($2) or ($3 <> '' and external_id = $3)) limit 1`,
			id, name, externalID).Scan(&other)
		if serr != nil {
			return nil, err
		}
		if err := mergeIdPGroups(ctx, tx, other, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `update flutics.idp_groups set display_name = $2, external_id = coalesce($3, external_id)
			where id = $1`, id, name, nullable(externalID)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetIdPGroup(ctx, id)
}

// mergeIdPGroups moves members and rules from one directory group to another.
func mergeIdPGroups(ctx context.Context, tx pgx.Tx, from, into string) error {
	if from == "" || from == into {
		return nil
	}
	if _, err := tx.Exec(ctx, `insert into flutics.idp_group_members(group_id, user_id, source, org_id)
		select $1, m.user_id, m.source, g.org_id from flutics.idp_group_members m
		join flutics.idp_groups g on g.id = $1
		where m.group_id = $2
		on conflict do nothing`, into, from); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.idp_group_members where group_id = $1`, from); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.idp_group_mappings f where f.group_id = $2
		and exists (select 1 from flutics.idp_group_mappings t where t.group_id = $1
		            and t.workspace_id = f.workspace_id and t.role_id = f.role_id)`, into, from); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.idp_group_mappings set group_id = $1 where group_id = $2`, into, from); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `delete from flutics.idp_groups where id = $1`, from)
	return err
}

// RenameIdPGroup changes a directory group's display name.
func (s *Service) RenameIdPGroup(ctx context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errf(400, "displayName is required")
	}
	_, err := s.DB.Exec(ctx, `update flutics.idp_groups set display_name = $2 where id = $1`, id, name)
	return err
}

// DeleteIdPGroup forgets a directory group, its rules and what they granted.
func (s *Service) DeleteIdPGroup(ctx context.Context, id string) error {
	g, err := s.GetIdPGroup(ctx, id)
	if err != nil {
		return err
	}
	if _, _, err := s.ClearSCIMGroup(ctx, g.Name); err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `delete from flutics.idp_groups where id = $1`, id)
	return err
}

// SetIdPGroupExternalID records the provider's identifier for a directory group
// (SCIM externalId), which is what mapping rules match first.
func (s *Service) SetIdPGroupExternalID(ctx context.Context, id, externalID string) error {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return nil
	}
	_, err := s.DB.Exec(ctx, `update flutics.idp_groups set external_id = $2 where id = $1`, id, externalID)
	return err
}
func (s *Service) IdPRulesSelect(ctx context.Context, userID, wsID string) bool {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists(
		select 1 from flutics.idp_group_members gm
		join flutics.idp_group_mappings m on m.group_id = gm.group_id
		where gm.user_id = $1 and m.workspace_id = $2)`, userID, wsID).Scan(&ok)
	return err == nil && ok
}

// FirstIdPWorkspace returns the slug of a workspace the person's IdP group
// rules put them in, so an instance sign-in lands somewhere usable.
func (s *Service) FirstIdPWorkspace(ctx context.Context, userID string) string {
	var slug string
	s.DB.QueryRow(ctx, `select w.slug from flutics.workspace_members m
		join flutics.workspaces w on w.id = m.workspace_id
		where m.user_id = $1
		  and exists (select 1 from flutics.idp_role_grants g where g.user_id = m.user_id and g.workspace_id = m.workspace_id)
		order by w.name limit 1`, userID).Scan(&slug)
	if slug != "" {
		return slug
	}
	var any string
	s.DB.QueryRow(ctx, `select w.slug from flutics.workspace_members m
		join flutics.workspaces w on w.id = m.workspace_id
		where m.user_id = $1 order by w.name limit 1`, userID).Scan(&any)
	return any
}
