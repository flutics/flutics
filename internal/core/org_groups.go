package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

// OrgGroup is an org-scoped group used as an RBAC subject.
type OrgGroup struct {
	ID          string     `json:"id"`
	OrgID       string     `json:"-"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	Description string     `json:"description"`
	Source      string     `json:"source"`
	ExternalID  *string    `json:"external_id,omitempty"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	Members     []Ref      `json:"members"`
}

// directoryOrgGroupSlug is the org_groups.slug for a directory identity; external_id
// wins over the workspace slug so same slug + different external_id stay distinct.
func directoryOrgGroupSlug(externalID, workspaceSlug string) string {
	if ext := strings.TrimSpace(externalID); ext != "" {
		return Slugify(ext)
	}
	return strings.TrimSpace(workspaceSlug)
}

// ListOrgGroups lists org groups for the request org.
func (s *Service) ListOrgGroups(ctx context.Context) ([]*OrgGroup, error) {
	rows, err := s.DB.Query(ctx, `select id, org_id, name, slug, description, source, external_id, synced_at, created_at
		from flutics.org_groups order by name`)
	if err != nil {
		return nil, err
	}
	out := []*OrgGroup{}
	byID := map[string]*OrgGroup{}
	for rows.Next() {
		g := &OrgGroup{Members: []Ref{}}
		if err := rows.Scan(&g.ID, &g.OrgID, &g.Name, &g.Slug, &g.Description, &g.Source, &g.ExternalID, &g.SyncedAt, &g.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
		byID[g.ID] = g
	}
	rows.Close()
	if len(byID) == 0 {
		return out, nil
	}
	mrows, err := s.DB.Query(ctx, `select ogm.group_id, u.id, u.name
		from flutics.org_group_members ogm
		join flutics.users u on u.id = ogm.user_id
		order by u.name`)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var gid string
		var r Ref
		if err := mrows.Scan(&gid, &r.ID, &r.Name); err != nil {
			mrows.Close()
			return nil, err
		}
		if g := byID[gid]; g != nil {
			g.Members = append(g.Members, r)
		}
	}
	mrows.Close()
	return out, nil
}

func (s *Service) GetOrgGroup(ctx context.Context, id string) (*OrgGroup, error) {
	gs, err := s.ListOrgGroups(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		if g.ID == id {
			return g, nil
		}
	}
	return nil, ErrNotFound
}

// EnsureOrgGroupsResult reports org groups matched or created for manifest declarations.
type EnsureOrgGroupsResult struct {
	Created  []string
	Existing []string
}

// EnsureOrgGroups inserts missing local org groups by slug (idempotent). Existing groups of any source are left unchanged.
func (s *Service) EnsureOrgGroups(ctx context.Context, actorID string, decls []manifest.GroupDecl, auditMeta map[string]any) (*EnsureOrgGroupsResult, error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	existing := map[string]bool{}
	rows, err := s.DB.Query(ctx, `select slug, name from flutics.org_groups where org_id = $1`, oid.String())
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var slug, gname string
		if err := rows.Scan(&slug, &gname); err != nil {
			rows.Close()
			return nil, err
		}
		markOrgGroupExists(gname, slug, existing)
	}
	rows.Close()
	out := &EnsureOrgGroupsResult{}
	for _, d := range decls {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		slug := Slugify(name)
		if orgGroupDeclaredExists(name, slug, existing) {
			out.Existing = append(out.Existing, name)
			continue
		}
		desc := strings.TrimSpace(d.Description)
		var id string
		err = s.DB.QueryRow(ctx, `insert into flutics.org_groups(org_id, name, slug, description, source)
			values ($1,$2,$3,$4,'local') on conflict (org_id, slug) do nothing returning id::text`,
			oid.String(), name, slug, desc).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			markOrgGroupExists(name, slug, existing)
			out.Existing = append(out.Existing, name)
			continue
		}
		if err != nil {
			return nil, err
		}
		markOrgGroupExists(name, slug, existing)
		out.Created = append(out.Created, name)
		meta := map[string]any{"source": "marketplace"}
		for k, v := range auditMeta {
			meta[k] = v
		}
		s.Audit(ctx, "", actorID, "", "group.create", name, meta)
	}
	return out, nil
}

func orgGroupDeclaredExists(name, slug string, existing map[string]bool) bool {
	return existing["n:"+strings.ToLower(strings.TrimSpace(name))] || existing["s:"+strings.ToLower(strings.TrimSpace(slug))]
}

// markOrgGroupExists records a group's name and slug in separate key spaces so a name
// like "finance-team" never shadows another group's slug.
func markOrgGroupExists(name, slug string, existing map[string]bool) {
	existing["n:"+strings.ToLower(strings.TrimSpace(name))] = true
	existing["s:"+strings.ToLower(strings.TrimSpace(slug))] = true
}

// CreateOrgGroup inserts a local org group.
func (s *Service) CreateOrgGroup(ctx context.Context, name, desc string) (*OrgGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "name is required")
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	var id string
	err = s.DB.QueryRow(ctx, `insert into flutics.org_groups(org_id, name, slug, description, source)
		values ($1,$2,$3,$4,'local') returning id::text`, oid.String(), name, Slugify(name), desc).Scan(&id)
	if isUnique(err) {
		return nil, errf(409, "a group with this name already exists")
	}
	if err != nil {
		return nil, err
	}
	return s.GetOrgGroup(ctx, id)
}

// UpdateOrgGroup renames or updates description on a local org group.
func (s *Service) UpdateOrgGroup(ctx context.Context, id string, name, desc *string) error {
	g, err := s.GetOrgGroup(ctx, id)
	if err != nil {
		return err
	}
	if g.Source != "local" {
		return errf(409, "this group is managed by your identity provider")
	}
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return errf(400, "name is required")
		}
		if _, err := s.DB.Exec(ctx, `update flutics.org_groups set name = $2, slug = $3 where id = $1 and source = 'local'`,
			id, n, Slugify(n)); err != nil {
			if isUnique(err) {
				return errf(409, "a group with this name already exists")
			}
			return err
		}
	}
	if desc != nil {
		if _, err := s.DB.Exec(ctx, `update flutics.org_groups set description = $2 where id = $1 and source = 'local'`, id, *desc); err != nil {
			return err
		}
	}
	return nil
}

// DeleteOrgGroup removes a local org group.
func (s *Service) DeleteOrgGroup(ctx context.Context, id string) error {
	g, err := s.GetOrgGroup(ctx, id)
	if err != nil {
		return err
	}
	if g.Source != "local" {
		return errf(409, "this group is managed by your identity provider")
	}
	tag, err := s.DB.Exec(ctx, `delete from flutics.org_groups where id = $1 and source = 'local'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetOrgGroupMembers replaces membership on an org group.
func (s *Service) SetOrgGroupMembers(ctx context.Context, groupID string, userIDs []string) error {
	g, err := s.GetOrgGroup(ctx, groupID)
	if err != nil {
		return err
	}
	if g.Source != "local" {
		return errf(409, "this group is managed by your identity provider")
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from flutics.org_group_members where group_id = $1`, groupID); err != nil {
		return err
	}
	for _, uid := range userIDs {
		var inOrg bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from flutics.users where id = $1 and org_id = $2)`, uid, oid.String()).Scan(&inOrg); err != nil {
			return err
		}
		if !inOrg {
			return errf(400, "unknown user %s", uid)
		}
		if _, err := tx.Exec(ctx, `insert into flutics.org_group_members(group_id, user_id, org_id) values ($1,$2,$3)
			on conflict do nothing`, groupID, uid, oid.String()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// UpsertOrgGroupFromDirectory mirrors a workspace or IdP group into org_groups.
func (s *Service) UpsertOrgGroupFromDirectory(ctx context.Context, name, slug, source, externalID string, synced bool) (string, error) {
	name = strings.TrimSpace(name)
	slug = strings.TrimSpace(slug)
	if name == "" {
		return "", errf(400, "name is required")
	}
	if slug == "" {
		slug = Slugify(name)
	}
	source = strings.TrimSpace(source)
	if source == "" {
		source = "scim"
	}
	ext := strings.TrimSpace(externalID)
	orgSlug := directoryOrgGroupSlug(ext, slug)
	oid, err := s.OrgID(ctx)
	if err != nil {
		return "", err
	}
	var id string
	if ext != "" {
		err = s.DB.QueryRow(ctx, `select id::text from flutics.org_groups where org_id = $1 and external_id = $2`,
			oid.String(), ext).Scan(&id)
	} else {
		err = s.DB.QueryRow(ctx, `select id::text from flutics.org_groups
			where org_id = $1 and coalesce(external_id, '') = '' and slug = $2`,
			oid.String(), orgSlug).Scan(&id)
	}
	if noRows(err) {
		syncedAt := any(nil)
		if synced {
			syncedAt = time.Now()
		}
		err = s.DB.QueryRow(ctx, `insert into flutics.org_groups(org_id, name, slug, source, external_id, synced_at)
			values ($1,$2,$3,$4,nullif($5,''),$6) returning id::text`,
			oid.String(), name, orgSlug, source, ext, syncedAt).Scan(&id)
		if isUnique(err) && ext != "" {
			err = s.DB.QueryRow(ctx, `select id::text from flutics.org_groups where org_id = $1 and external_id = $2`,
				oid.String(), ext).Scan(&id)
		} else if isUnique(err) {
			err = s.DB.QueryRow(ctx, `select id::text from flutics.org_groups
				where org_id = $1 and coalesce(external_id, '') = '' and slug = $2`,
				oid.String(), orgSlug).Scan(&id)
		}
		if err != nil {
			return "", err
		}
		return id, nil
	}
	if err != nil {
		return "", err
	}
	syncedAt := any(nil)
	if synced {
		syncedAt = time.Now()
	}
	_, err = s.DB.Exec(ctx, `update flutics.org_groups set name = $2, slug = $3, source = $4,
		external_id = coalesce(nullif($5,''), external_id), synced_at = coalesce($6, synced_at)
		where id = $1`, id, name, orgSlug, source, ext, syncedAt)
	return id, nil
}

// MirrorWorkspaceGroupToOrg upserts the org group that mirrors a workspace directory group.
func (s *Service) MirrorWorkspaceGroupToOrg(ctx context.Context, wsID, groupID string) error {
	g, err := s.GetGroup(ctx, wsID, groupID)
	if err != nil {
		return err
	}
	if g.Source == "local" {
		return nil
	}
	ext := ""
	if g.ExternalID != nil {
		ext = *g.ExternalID
	}
	ids := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		ids = append(ids, m.ID)
	}
	return s.ReplaceOrgGroupMembersFromDirectory(ctx, g.Name, directoryOrgGroupSlug(ext, g.Slug), g.Source, ext, ids)
}

// MirrorIdPGroupToOrg upserts org membership from an instance directory group.
func (s *Service) MirrorIdPGroupToOrg(ctx context.Context, groupID string) error {
	ig, err := s.GetIdPGroup(ctx, groupID)
	if err != nil {
		return err
	}
	return s.ReplaceOrgGroupMembersFromDirectory(ctx, ig.Name, directoryOrgGroupSlug(ig.ExternalID, Slugify(ig.Name)), "scim", ig.ExternalID, ig.MemberIDs)
}

// ReplaceOrgGroupMembersFromDirectory sets members on the org group matched by identity key.
func (s *Service) ReplaceOrgGroupMembersFromDirectory(ctx context.Context, name, slug, source, externalID string, userIDs []string) error {
	id, err := s.UpsertOrgGroupFromDirectory(ctx, name, slug, source, externalID, true)
	if err != nil {
		return err
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from flutics.org_group_members where group_id = $1`, id); err != nil {
		return err
	}
	for _, uid := range userIDs {
		var inOrg bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from flutics.users where id = $1 and org_id = $2)`, uid, oid.String()).Scan(&inOrg); err != nil {
			return err
		}
		if !inOrg {
			return errf(400, "unknown user %s", uid)
		}
		if _, err := tx.Exec(ctx, `insert into flutics.org_group_members(group_id, user_id, org_id) values ($1,$2,$3) on conflict do nothing`,
			id, uid, oid.String()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
