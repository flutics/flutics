package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Folder is a workspace-scoped app container (FOLDERS_DESIGN_REVIEW.md §3).
// Depth is limited to 5 and cycles are rejected by SQL triggers in migration 0038.
type Folder struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	ParentID    *string   `json:"parent_id,omitempty"`
	Name        string    `json:"name"`
	CreatedBy   *string   `json:"created_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	// Computed for listing.
	Subfolders int `json:"subfolders"`
	Apps       int `json:"apps"`
}

const folderCols = `f.id, f.workspace_id, f.parent_id, f.name, f.created_by, f.created_at,
	(select count(*) from flutics.folders c where c.parent_id = f.id)::int,
	(select count(*) from flutics.apps ap where ap.folder_id = f.id)::int`

func scanFolder(row pgRow) (*Folder, error) {
	f := &Folder{}
	err := row.Scan(&f.ID, &f.WorkspaceID, &f.ParentID, &f.Name, &f.CreatedBy, &f.CreatedAt, &f.Subfolders, &f.Apps)
	if noRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// pgRow is the minimal row interface shared by QueryRow and Query.
type pgRow interface {
	Scan(dest ...any) error
}

// ListFolders returns the direct children of parentID (nil = workspace root).
func (s *Service) ListFolders(ctx context.Context, wsID string, parentID *string) ([]*Folder, error) {
	rows, err := s.DB.Query(ctx, `select `+folderCols+` from flutics.folders f
		where f.workspace_id = $1 and f.parent_id is not distinct from $2 order by f.name`, wsID, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListAllFolders returns every folder in a workspace (flat=1 UI helper for
// move targets); it has no parent filter so callers can build the tree.
func (s *Service) ListAllFolders(ctx context.Context, wsID string) ([]*Folder, error) {
	rows, err := s.DB.Query(ctx, `select `+folderCols+` from flutics.folders f
		where f.workspace_id = $1 order by f.name`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetFolder returns one folder, scoped to the workspace.
func (s *Service) GetFolder(ctx context.Context, wsID, folderID string) (*Folder, error) {
	return scanFolder(s.DB.QueryRow(ctx, `select `+folderCols+` from flutics.folders f
		where f.id = $1 and f.workspace_id = $2`, folderID, wsID))
}

// CreateFolder inserts a folder; the SQL trigger enforces same-workspace parent,
// depth <= 5 and no cycles, the unique index enforces one name per parent.
func (s *Service) CreateFolder(ctx context.Context, wsID string, parentID *string, name, createdBy string) (*Folder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "folder name is required")
	}
	var id string
	if err := s.DB.QueryRow(ctx, `insert into flutics.folders (workspace_id, parent_id, name, created_by, org_id)
		values ($1, $2, $3, $4, (select w.org_id from flutics.workspaces w where w.id = $1)) returning id`, wsID, parentID, name, createdBy).Scan(&id); err != nil {
		return nil, mapFolderErr(err)
	}
	return s.GetFolder(ctx, wsID, id)
}

// RenameFolder changes a folder's name (unique per parent).
func (s *Service) RenameFolder(ctx context.Context, wsID, folderID, name string) (*Folder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "folder name is required")
	}
	var id string
	if err := s.DB.QueryRow(ctx, `update flutics.folders set name = $3
		where id = $1 and workspace_id = $2 returning id`, folderID, wsID, name).Scan(&id); err != nil {
		return nil, mapFolderErr(err)
	}
	return s.GetFolder(ctx, wsID, id)
}

// MoveFolder re-parents a folder (nil = root). Cycles and depth are SQL-enforced.
func (s *Service) MoveFolder(ctx context.Context, wsID, folderID string, parentID *string) (*Folder, error) {
	var id string
	if err := s.DB.QueryRow(ctx, `update flutics.folders set parent_id = $3
		where id = $1 and workspace_id = $2 returning id`, folderID, wsID, parentID).Scan(&id); err != nil {
		return nil, mapFolderErr(err)
	}
	return s.GetFolder(ctx, wsID, id)
}

// DeleteFolder removes an empty folder only; non-empty (subfolders or apps) is
// refused per the phase-1 decision (spec §5, §11 Q3: refuse, never cascade).
func (s *Service) DeleteFolder(ctx context.Context, wsID, folderID string) error {
	if _, err := s.GetFolder(ctx, wsID, folderID); err != nil {
		return err
	}
	var subs, apps int
	if err := s.DB.QueryRow(ctx, `select
		(select count(*)::int from flutics.folders where parent_id = $1),
		(select count(*)::int from flutics.apps where folder_id = $1)`, folderID).Scan(&subs, &apps); err != nil {
		return err
	}
	if subs+apps > 0 {
		return errf(400, "folder not empty: move or delete its %d subfolders and %d apps first", subs, apps)
	}
	if _, err := s.DB.Exec(ctx, `delete from flutics.folders where id = $1 and workspace_id = $2`, folderID, wsID); err != nil {
		return mapFolderErr(err)
	}
	return nil
}

// SetAppFolder moves an app to a folder (nil = workspace root). A move never
// changes access: app visibility stays workspace-role + shares (spec §8 test 5).
func (s *Service) SetAppFolder(ctx context.Context, wsID, appID string, folderID *string) error {
	// The target folder must live in the same workspace; enforcing it here (not
	// only in the handler) keeps the invariant even if a caller forgets (PR review).
	tag, err := s.DB.Exec(ctx, `update flutics.apps set folder_id = $3, updated_at = now()
		where id = $1 and workspace_id = $2
		  and ($3::uuid is null or exists (
			select 1 from flutics.folders f where f.id = $3::uuid and f.workspace_id = $2))`,
		appID, wsID, folderID)
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23503" {
			return errf(404, "folder not found")
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// FolderPath returns the ancestor chain root-first, ending with the folder itself.
func (s *Service) FolderPath(ctx context.Context, wsID, folderID string) ([]*Folder, error) {
	rows, err := s.DB.Query(ctx, `with recursive chain as (
			select f.id, f.workspace_id, f.parent_id, f.name, f.created_by, f.created_at, 1 as depth
			from flutics.folders f where f.id = $1 and f.workspace_id = $2
			union all
			select f.id, f.workspace_id, f.parent_id, f.name, f.created_by, f.created_at, c.depth + 1
			from flutics.folders f join chain c on f.id = c.parent_id
		) select id, workspace_id, parent_id, name, created_by, created_at from chain order by depth desc`, folderID, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Folder{}
	for rows.Next() {
		f := &Folder{}
		if err := rows.Scan(&f.ID, &f.WorkspaceID, &f.ParentID, &f.Name, &f.CreatedBy, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, rows.Err()
}

// FolderPathString renders "A / B / C" for MCP folder_path and breadcrumbs.
func FolderPathString(path []*Folder) string {
	names := make([]string, 0, len(path))
	for _, f := range path {
		names = append(names, f.Name)
	}
	return strings.Join(names, "/")
}

// mapFolderErr turns SQL constraint violations from migration 0038 into 4xx errors.
func mapFolderErr(err error) error {
	if err == nil {
		return nil
	}
	if noRows(err) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return errf(409, "a folder with this name already exists here")
		case "23514": // trigger-raised: cycle, depth or cross-workspace parent
			return errf(400, "%s", pe.Message)
		case "23503":
			return ErrNotFound
		}
	}
	return err
}
