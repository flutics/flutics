package core

import (
	"context"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

// App/folder shares (FOLDERS_DESIGN_REVIEW.md §3-§5). Phase 1 ships Viewer
// only: open the app and run read-only queries under the app's own RLS; never
// actions, publish, delete, move or manage shares. Public rows carry a NULL
// subject and NULL level. Revocation is a hard DELETE plus an epoch bump
// (workspaces.shares_epoch) so live app tokens and signed URLs die on the
// next request.

// ShareLevelViewer is the only non-public share level in phase 1.
const ShareLevelViewer = "viewer"

// Share is one row of flutics.shares.
type Share struct {
	ID          string    `json:"id"`
	FolderID    *string   `json:"folder_id,omitempty"`
	AppID       *string   `json:"app_id,omitempty"`
	SubjectType string    `json:"subject_type"`
	SubjectID   *string   `json:"subject_id,omitempty"`
	Level       *string   `json:"level"`
	CreatedBy   *string   `json:"created_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	SubjectName string    `json:"subject_name,omitempty"`
}

// ShareTarget binds a share id to the folder or app named in the request path,
// so authority over one target can never revoke another target's share
// (PR review: share-revoke IDOR). Exactly one of FolderID/AppID is set.
type ShareTarget struct {
	ShareID  string
	FolderID string
	AppID    string
}

// SharingEnabled reports the workspace opt-in for cross-workspace sharing (off by default, spec D3).
func (s *Service) SharingEnabled(ctx context.Context, wsID string) bool {
	var on bool
	s.DB.QueryRow(ctx, `select sharing_enabled from flutics.workspaces where id = $1`, wsID).Scan(&on)
	return on
}

// SetSharingEnabled flips the workspace opt-in (workspace Admin route).
func (s *Service) SetSharingEnabled(ctx context.Context, wsID string, on bool) error {
	tag, err := s.DB.Exec(ctx, `update flutics.workspaces set sharing_enabled = $2 where id = $1`, wsID, on)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SharesEpoch returns the current revocation epoch of a workspace.
func (s *Service) SharesEpoch(ctx context.Context, wsID string) int64 {
	var ep int64
	s.DB.QueryRow(ctx, `select shares_epoch from flutics.workspaces where id = $1`, wsID).Scan(&ep)
	return ep
}

// ListShares returns the shares on one target (exactly one of folderID/appID set).
func (s *Service) ListShares(ctx context.Context, wsID string, folderID, appID *string) ([]*Share, error) {
	rows, err := s.DB.Query(ctx, shareSelect+`
		where (sh.folder_id = $1 and $1::uuid is not null and f.workspace_id = $3)
		   or (sh.app_id = $2 and $2::uuid is not null and a.workspace_id = $3)
		order by sh.created_at`, folderID, appID, wsID)
	if err != nil {
		return nil, err
	}
	return scanShares(rows)
}

const shareSelect = `select sh.id, sh.folder_id, sh.app_id, sh.subject_type, sh.subject_id, sh.level, sh.created_by, sh.created_at,
	coalesce(su.name, su.email, w.name, g.name, og.name, 'Public link')
	from flutics.shares sh
	left join flutics.folders f on f.id = sh.folder_id
	left join flutics.apps a on a.id = sh.app_id
	left join flutics.users su on su.id = sh.subject_id and sh.subject_type = 'user'
	left join flutics.workspaces w on w.id = sh.subject_id and sh.subject_type = 'workspace'
	left join flutics.groups g on g.id = sh.subject_id and sh.subject_type = 'group'
	left join flutics.org_groups og on og.id = sh.subject_id and sh.subject_type = 'team'`

func scanShares(rows pgx.Rows) ([]*Share, error) {
	defer rows.Close()
	out := []*Share{}
	for rows.Next() {
		sh := &Share{}
		if err := rows.Scan(&sh.ID, &sh.FolderID, &sh.AppID, &sh.SubjectType, &sh.SubjectID, &sh.Level, &sh.CreatedBy, &sh.CreatedAt, &sh.SubjectName); err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// GetShare loads one share with its resolved subject name.
func (s *Service) GetShare(ctx context.Context, shareID string) (*Share, error) {
	rows, err := s.DB.Query(ctx, shareSelect+` where sh.id = $1`, shareID)
	if err != nil {
		return nil, err
	}
	out, err := scanShares(rows)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out[0], nil
}

// CreateShare grants a share. Validation order per spec §5: target exists →
// sharing enabled → level legal → subject valid. The caller's authority
// (apps:update + Admin-or-owner) is checked in the route layer. User and
// workspace subjects must belong to the home workspace's org (same company).
func (s *Service) CreateShare(ctx context.Context, wsID, actorID string, folderID, appID *string, subjectType string, subjectID *string) (*Share, error) {
	if (folderID == nil) == (appID == nil) {
		return nil, errf(400, "exactly one of folder_id or app_id is required")
	}
	// 1. target exists in this workspace
	if folderID != nil {
		if _, err := s.GetFolder(ctx, wsID, *folderID); err != nil {
			return nil, err
		}
	} else {
		var n int
		if err := s.DB.QueryRow(ctx, `select count(*)::int from flutics.apps where id = $1 and workspace_id = $2`, *appID, wsID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, ErrNotFound
		}
	}
	// 2. workspace opt-in
	if !s.SharingEnabled(ctx, wsID) {
		return nil, errf(403, "sharing is disabled for this workspace")
	}
	var homeOrgID string
	if err := s.DB.QueryRow(ctx, `select org_id from flutics.workspaces where id = $1`, wsID).Scan(&homeOrgID); err != nil {
		return nil, err
	}
	// 3/4. subject + level
	var level *string
	switch subjectType {
	case "public":
		if subjectID != nil {
			return nil, errf(400, "public shares take no subject")
		}
	case "user":
		if subjectID == nil {
			return nil, errf(400, "subject_id is required")
		}
		var userOrg string
		if err := s.DB.QueryRow(ctx, `select org_id from flutics.users where id = $1`, *subjectID).Scan(&userOrg); err != nil || userOrg == "" {
			return nil, errf(404, "user not found")
		}
		if userOrg != homeOrgID {
			return nil, errf(400, "cannot share with a user outside your organization")
		}
		level = strPtr(ShareLevelViewer)
	case "workspace":
		if subjectID == nil {
			return nil, errf(400, "subject_id is required")
		}
		if *subjectID == wsID {
			return nil, errf(400, "cannot share with the home workspace")
		}
		var subOrg string
		if err := s.DB.QueryRow(ctx, `select org_id from flutics.workspaces where id = $1`, *subjectID).Scan(&subOrg); err != nil || subOrg == "" {
			return nil, errf(404, "workspace not found")
		}
		if subOrg != homeOrgID {
			return nil, errf(400, "cannot share with a workspace outside your organization")
		}
		level = strPtr(ShareLevelViewer)
	case "group":
		if subjectID == nil {
			return nil, errf(400, "subject_id is required")
		}
		// groups are workspace-scoped: a group share only reaches groups of the sharing workspace (spec D6)
		var n int
		if err := s.DB.QueryRow(ctx, `select count(*)::int from flutics.groups where id = $1 and workspace_id = $2`, *subjectID, wsID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errf(404, "group not found in this workspace")
		}
		level = strPtr(ShareLevelViewer)
	case "team":
		if subjectID == nil {
			return nil, errf(400, "subject_id is required")
		}
		var n int
		if err := s.DB.QueryRow(ctx, `select count(*)::int from flutics.org_groups where id = $1 and org_id = $2`, *subjectID, homeOrgID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errf(404, "team not found in this organization")
		}
		level = strPtr(ShareLevelViewer)
	default:
		return nil, errf(400, "unknown subject_type %q", subjectType)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, `insert into flutics.shares (folder_id, app_id, subject_type, subject_id, level, created_by, org_id)
		values ($1, $2, $3, $4, $5, $6, (select w.org_id from flutics.workspaces w where w.id = $7)) returning id`, folderID, appID, subjectType, subjectID, level, actorID, wsID).Scan(&id); err != nil {
		if isUnique(err) {
			return nil, errf(409, "share already exists")
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update flutics.workspaces set shares_epoch = shares_epoch + 1 where id = $1`, wsID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetShare(ctx, id)
}

// RevokeShare hard-deletes a share and bumps the revocation epoch (spec §5:
// never a soft delete; §8g-2: effective on the next request). The share must
// belong to the folder or app named in the request path, so authority over one
// target can never revoke another target's share (PR review: share-revoke IDOR).
func (s *Service) RevokeShare(ctx context.Context, wsID string, t ShareTarget) (*Share, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id string
	if t.FolderID != "" {
		err = tx.QueryRow(ctx, `select sh.id from flutics.shares sh
			join flutics.folders f on f.id = sh.folder_id
			where sh.id = $1::uuid and sh.folder_id = $2::uuid and f.workspace_id = $3::uuid
			for update`, t.ShareID, t.FolderID, wsID).Scan(&id)
	} else if t.AppID != "" {
		err = tx.QueryRow(ctx, `select sh.id from flutics.shares sh
			join flutics.apps a on a.id = sh.app_id
			where sh.id = $1::uuid and sh.app_id = $2::uuid and a.workspace_id = $3::uuid
			for update`, t.ShareID, t.AppID, wsID).Scan(&id)
	} else {
		return nil, ErrNotFound
	}
	if noRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.shares where id = $1`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update flutics.workspaces set shares_epoch = shares_epoch + 1 where id = $1`, wsID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	sh, err := s.GetShare(ctx, id)
	if err != nil {
		// deleted already; return the bare id so callers can still audit
		return &Share{ID: id}, nil
	}
	return sh, nil
}

// UserHasShareOnApp reports whether an active share (user/group/workspace
// subject, direct or via a folder subtree) grants the user read access to one
// app. Evaluated against current DB state on every call — no caching, so
// revocation takes effect immediately (spec §8g-2). Public shares are NOT
// matched here; they belong to the anonymous link path.
func (s *Service) UserHasShareOnApp(ctx context.Context, userID, appID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(`+shareMatchSQL()+`)`, userID, appID).Scan(&ok)
	return ok
}

// UserShareCanExecuteOnApp reports whether the user may enter the action path
// via a live Viewer share; CheckRuntimeAccess still requires allow_shared per action.
func (s *Service) UserShareCanExecuteOnApp(ctx context.Context, userID, appID string) bool {
	return s.UserHasShareOnApp(ctx, userID, appID)
}

// UserShareIDForApp returns one matching share id for audit (direct or folder subtree).
func (s *Service) UserShareIDForApp(ctx context.Context, userID, appID string) string {
	var id string
	s.DB.QueryRow(ctx, `select sh.id from flutics.shares sh
		join flutics.apps a on a.id = $2::uuid
		where sh.subject_type in ('user','group','workspace','team')
		  and (`+subjectMatchSQL(`sh`)+`)
		  and (
			sh.app_id = a.id
			or (sh.folder_id is not null and a.folder_id is not null and exists (
				with recursive sub as (
					select sh.folder_id as id
					union all
					select f.id from flutics.folders f join sub on f.parent_id = sub.id
				) select 1 from sub where sub.id = a.folder_id))
		  )
		order by sh.created_at desc limit 1`, userID, appID).Scan(&id)
	return id
}

// AppHasAllowSharedAction reports whether the live manifest opts any action into shared callers.
func (s *Service) AppHasAllowSharedAction(ctx context.Context, appID string) bool {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return false
	}
	for _, a := range rt.M.Actions {
		if a.AllowShared {
			return true
		}
	}
	return false
}

// UserRecipientWorkspaceID returns the user's oldest workspace membership, if any.
func (s *Service) UserRecipientWorkspaceID(ctx context.Context, userID string) string {
	var wsID string
	s.DB.QueryRow(ctx, `select workspace_id from flutics.workspace_members where user_id = $1 order by created_at limit 1`, userID).Scan(&wsID)
	return wsID
}

// UserHasAnyShareInWorkspace reports whether the user is a share recipient of
// anything in a workspace (shared-principal gate, spec §8g-1).
func (s *Service) UserHasAnyShareInWorkspace(ctx context.Context, wsID, userID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(
		select 1 from flutics.shares sh
		where (sh.app_id in (select id from flutics.apps where workspace_id = $2)
			or sh.folder_id in (select id from flutics.folders where workspace_id = $2))
		and (`+subjectMatchSQL(`sh`)+`))`, userID, wsID).Scan(&ok)
	return ok
}

// subjectMatchSQL matches a share row alias against a user via user, group or
// workspace membership ($1 = user id).
func subjectMatchSQL(alias string) string {
	return `(
		(` + alias + `.subject_type = 'user' and ` + alias + `.subject_id = $1::uuid)
		or (` + alias + `.subject_type = 'group' and exists (select 1 from flutics.group_members gm where gm.group_id = ` + alias + `.subject_id and gm.user_id = $1::uuid))
		or (` + alias + `.subject_type = 'workspace' and exists (select 1 from flutics.workspace_members wm where wm.workspace_id = ` + alias + `.subject_id and wm.user_id = $1::uuid))
		or (` + alias + `.subject_type = 'team' and exists (select 1 from flutics.org_group_members ogm where ogm.group_id = ` + alias + `.subject_id and ogm.user_id = $1::uuid))
	)`
}

// shareMatchSQL: $1 = user id, $2 = app id. Direct app share or folder share
// where the app's folder lies in the shared folder's subtree.
func shareMatchSQL() string {
	return `
	select 1 from flutics.shares sh
	join flutics.apps a on a.id = $2::uuid
	where sh.subject_type in ('user','group','workspace','team')
	  and (` + subjectMatchSQL(`sh`) + `)
	  and (
		sh.app_id = a.id
		or (sh.folder_id is not null and a.folder_id is not null and exists (
			with recursive sub as (
				select sh.folder_id as id
				union all
				select f.id from flutics.folders f join sub on f.parent_id = sub.id
			) select 1 from sub where sub.id = a.folder_id))
	  )`
}

// SharedApp is the "Shared with me" projection (spec A5): no home-workspace
// detail beyond its slug, no members, no settings, no other apps.
type SharedApp struct {
	AppID         string                             `json:"app_id"`
	Slug          string                             `json:"slug"`
	Name          string                             `json:"name"`
	Labels        map[string]manifest.LocalizedLabel `json:"labels,omitempty"`
	Kind          string                             `json:"kind"`
	Color         string                             `json:"color,omitempty"`
	Version       string                             `json:"version,omitempty"`
	FolderID      *string                            `json:"folder_id,omitempty"`
	FolderPath    string                             `json:"folder_path,omitempty"`
	Level         string                             `json:"level"`
	CanExecute    bool                               `json:"can_execute,omitempty"`
	ViaName       string                             `json:"via_name"`
	WorkspaceSlug string                             `json:"workspace"`
	URL           string                             `json:"url"`
}

// SharesForUser lists apps shared with a user across all workspaces, deduped
// per app (max(level) shape kept for phase 2), with a via_name badge.
func (s *Service) SharesForUser(ctx context.Context, userID string) ([]*SharedApp, error) {
	rows, err := s.DB.Query(ctx, `
		with recursive fold(id, root) as (
			select f.id, f.id from flutics.folders f
			union all
			select f.id, fold.root from flutics.folders f join fold on f.parent_id = fold.id
		)
		select distinct on (a.id)
			a.id, a.slug, a.name, a.kind, a.color, av.version, a.folder_id, coalesce(sh.level, 'viewer'),
			coalesce(su.name, su.email, w.name, g.name, og.name, 'Public link'),
			ws.slug, av.manifest
		from flutics.shares sh
		join flutics.apps a on sh.app_id = a.id
		   or exists (select 1 from fold where fold.id = a.folder_id and fold.root = sh.folder_id)
		join flutics.app_versions av on av.id = a.current_version_id
		join flutics.workspaces ws on ws.id = a.workspace_id
		left join flutics.users su on su.id = sh.subject_id and sh.subject_type = 'user'
		left join flutics.workspaces w on w.id = sh.subject_id and sh.subject_type = 'workspace'
		left join flutics.groups g on g.id = sh.subject_id and sh.subject_type = 'group'
		left join flutics.org_groups og on og.id = sh.subject_id and sh.subject_type = 'team'
		where sh.subject_type in ('user','group','workspace','team')
		  and (`+subjectMatchSQL(`sh`)+`)
		order by a.id, sh.created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SharedApp{}
	for rows.Next() {
		sp := &SharedApp{}
		var wsSlug string
		var mj []byte
		if err := rows.Scan(&sp.AppID, &sp.Slug, &sp.Name, &sp.Kind, &sp.Color, &sp.Version, &sp.FolderID, &sp.Level, &sp.ViaName, &wsSlug, &mj); err != nil {
			return nil, err
		}
		sp.WorkspaceSlug = wsSlug
		if m, err := manifest.FromJSON(mj); err == nil {
			sp.Labels = m.Labels
		}
		if sp.FolderID != nil {
			if path, err := s.FolderPath(ctx, s.appWorkspaceID(ctx, sp.AppID), *sp.FolderID); err == nil {
				sp.FolderPath = FolderPathString(path)
			}
		}
		if sp.Kind == "app" {
			sp.URL = s.ShellAppURL(ctx, wsSlug, sp.Slug)
		}
		sp.CanExecute = s.AppHasAllowSharedAction(ctx, sp.AppID)
		out = append(out, sp)
	}
	return out, rows.Err()
}

// ListPins returns the user's pinned apps (compact refs; dead pins are gone via FK cascade).
func (s *Service) ListPins(ctx context.Context, userID string) ([]*SharedApp, error) {
	rows, err := s.DB.Query(ctx, `select a.id, a.slug, a.name, a.kind, a.color, av.version, a.folder_id, 'viewer', '', ws.slug, av.manifest
		from flutics.app_pins p
		join flutics.apps a on a.id = p.app_id
		join flutics.app_versions av on av.id = a.current_version_id
		join flutics.workspaces ws on ws.id = a.workspace_id
		where p.user_id = $1
		order by p.created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SharedApp{}
	for rows.Next() {
		sp := &SharedApp{}
		var wsSlug string
		var mj []byte
		if err := rows.Scan(&sp.AppID, &sp.Slug, &sp.Name, &sp.Kind, &sp.Color, &sp.Version, &sp.FolderID, &sp.Level, &sp.ViaName, &wsSlug, &mj); err != nil {
			return nil, err
		}
		sp.WorkspaceSlug = wsSlug
		if m, err := manifest.FromJSON(mj); err == nil {
			sp.Labels = m.Labels
		}
		if sp.FolderID != nil {
			if path, err := s.FolderPath(ctx, s.appWorkspaceID(ctx, sp.AppID), *sp.FolderID); err == nil {
				sp.FolderPath = FolderPathString(path)
			}
		}
		if sp.Kind == "app" {
			sp.URL = s.ShellAppURL(ctx, wsSlug, sp.Slug)
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// SetPin pins an app for a user; ClearPin removes the pin. Pinning requires
// access to the app — workspace membership or a live share — so a pin can never
// be used to probe or list an app the caller cannot see (PR review).
func (s *Service) SetPin(ctx context.Context, userID, appID string) error {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists(
		select 1 from flutics.apps a
		join flutics.workspace_members wm on wm.workspace_id = a.workspace_id and wm.user_id = $1::uuid
		where a.id = $2::uuid
		union all
		select 1 where exists(`+shareMatchSQL()+`))`, userID, appID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.app_pins (user_id, app_id, org_id)
		values ($1, $2, (select a.org_id from flutics.apps a where a.id = $2)) on conflict do nothing`, userID, appID)
	return err
}

func (s *Service) ClearPin(ctx context.Context, userID, appID string) error {
	_, err := s.DB.Exec(ctx, `delete from flutics.app_pins where user_id = $1 and app_id = $2`, userID, appID)
	return err
}

// appWorkspaceID returns an app's workspace (folder paths are workspace-scoped).
func (s *Service) appWorkspaceID(ctx context.Context, appID string) string {
	var wsID string
	s.DB.QueryRow(ctx, `select workspace_id from flutics.apps where id = $1`, appID).Scan(&wsID)
	return wsID
}

func (s *Service) userExists(ctx context.Context, userID string) bool {
	var n int
	s.DB.QueryRow(ctx, `select count(*)::int from flutics.users where id = $1`, userID).Scan(&n)
	return n > 0
}
