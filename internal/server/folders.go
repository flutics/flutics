package server

import (
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// Folders, app moves and cross-workspace shares (FOLDERS_DESIGN_REVIEW.md §5).
// Per spec there is NO folders:* permission: folder CRUD/move sit under
// apps:create/apps:update so existing custom roles keep working. Share
// management additionally requires workspace Admin (workspaces:update) or
// ownership of the folder/app (created_by).

func (s *Server) listFolders(c *Ctx) error {
	if c.R.URL.Query().Get("flat") == "1" {
		out, err := s.Svc.ListAllFolders(c.R.Context(), c.WS.ID)
		if err != nil {
			return err
		}
		return c.OK(out)
	}
	var parent *string
	if p := strings.TrimSpace(c.R.URL.Query().Get("parent")); p != "" {
		parent = &p
	}
	out, err := s.Svc.ListFolders(c.R.Context(), c.WS.ID, parent)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) createFolder(c *Ctx) error {
	var in struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	f, err := s.Svc.CreateFolder(c.R.Context(), c.WS.ID, in.ParentID, in.Name, c.P.UserID)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "folder.create", f.Name, map[string]any{"folder_id": f.ID})
	return c.OK(f)
}

func (s *Server) patchFolder(c *Ctx) error {
	id := c.Param("id")
	if _, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	if !s.folderManaged(c, id) {
		return shareAuthorityErr
	}
	var in map[string]any
	if err := c.Bind(&in); err != nil {
		return err
	}
	var f *core.Folder
	var err error
	if v, ok := in["name"].(string); ok && strings.TrimSpace(v) != "" {
		if f, err = s.Svc.RenameFolder(c.R.Context(), c.WS.ID, id, v); err != nil {
			return err
		}
		s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "folder.update", f.Name, map[string]any{"folder_id": id, "name": v})
	}
	if v, ok := in["parent_id"]; ok {
		var parent *string
		if p, isStr := v.(string); isStr && p != "" {
			parent = &p
		}
		if f, err = s.Svc.MoveFolder(c.R.Context(), c.WS.ID, id, parent); err != nil {
			return err
		}
		s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "folder.move", f.Name, map[string]any{"folder_id": id, "parent_id": v})
	}
	if f == nil {
		return &core.Error{Status: 400, Msg: "nothing to update: send name and/or parent_id"}
	}
	return c.OK(f)
}

func (s *Server) deleteFolder(c *Ctx) error {
	id := c.Param("id")
	f, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, id)
	if err != nil {
		return err
	}
	if !s.folderManaged(c, id) {
		return shareAuthorityErr
	}
	if err := s.Svc.DeleteFolder(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "folder.delete", f.Name, map[string]any{"folder_id": id})
	return c.OK(map[string]any{"deleted": id})
}

// folderManaged reports whether the caller is workspace Admin or the folder's creator.
func (s *Server) folderManaged(c *Ctx, folderID string) bool {
	if c.Perms.Has(rbac.WorkspacesUpdate) {
		return true
	}
	f, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, folderID)
	return err == nil && f.CreatedBy != nil && *f.CreatedBy == c.P.UserID
}

var shareAuthorityErr = &core.Error{Status: 403, Msg: "folder/app owner or workspace admin required"}

func (s *Server) setAppFolder(c *Ctx) error {
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return err
	}
	var in struct {
		FolderID *string `json:"folder_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.FolderID != nil {
		if _, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, *in.FolderID); err != nil {
			return err
		}
	}
	if err := s.Svc.SetAppFolder(c.R.Context(), c.WS.ID, a.ID, in.FolderID); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "app.folder.move", a.Slug, map[string]any{"app_id": a.ID, "folder_id": in.FolderID})
	return c.OK(map[string]any{"app": a.Slug, "folder_id": in.FolderID})
}

// --- shares ---

func (s *Server) listFolderShares(c *Ctx) error {
	id := c.Param("id")
	if _, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	out, err := s.Svc.ListShares(c.R.Context(), c.WS.ID, &id, nil)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) listAppShares(c *Ctx) error {
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return err
	}
	out, err := s.Svc.ListShares(c.R.Context(), c.WS.ID, nil, &a.ID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

type shareIn struct {
	SubjectType string  `json:"subject_type"`
	SubjectID   *string `json:"subject_id"`
}

func (s *Server) createFolderShare(c *Ctx) error {
	id := c.Param("id")
	if _, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	if !s.folderManaged(c, id) {
		return shareAuthorityErr
	}
	var in shareIn
	if err := c.Bind(&in); err != nil {
		return err
	}
	// A1: a share may never exceed the granter's own effective access. Phase 1
	// has exactly one level ('viewer') and granting already requires
	// apps:update on the workspace, so the bound holds by construction.
	// shortcut: when phase 2 adds finer levels, cap the granted level by the
	// granter's own effective level here.
	sh, err := s.Svc.CreateShare(c.R.Context(), c.WS.ID, c.P.UserID, &id, nil, in.SubjectType, in.SubjectID)
	if err != nil {
		return err
	}
	s.auditShare(c, "folder.share", sh, id, "")
	return c.OK(sh)
}

func (s *Server) createAppShare(c *Ctx) error {
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return err
	}
	if !s.appManaged(c, a) {
		return shareAuthorityErr
	}
	var in shareIn
	if err := c.Bind(&in); err != nil {
		return err
	}
	sh, err := s.Svc.CreateShare(c.R.Context(), c.WS.ID, c.P.UserID, nil, &a.ID, in.SubjectType, in.SubjectID)
	if err != nil {
		return err
	}
	s.auditShare(c, "app.share", sh, "", a.Slug)
	return c.OK(sh)
}

// appManaged reports whether the caller is workspace Admin or the app's creator.
func (s *Server) appManaged(c *Ctx, a *core.AppRef) bool {
	return c.Perms.Has(rbac.WorkspacesUpdate) || (a.CreatedBy != nil && *a.CreatedBy == c.P.UserID)
}

func (s *Server) revokeFolderShare(c *Ctx) error {
	id := c.Param("id")
	if _, err := s.Svc.GetFolder(c.R.Context(), c.WS.ID, id); err != nil {
		return err
	}
	if !s.folderManaged(c, id) {
		return shareAuthorityErr
	}
	sh, err := s.Svc.RevokeShare(c.R.Context(), c.WS.ID, core.ShareTarget{ShareID: c.Param("sid"), FolderID: id})
	if err != nil {
		return err
	}
	s.auditShare(c, "folder.unshare", sh, id, "")
	return c.OK(map[string]any{"revoked": sh.ID})
}

func (s *Server) revokeAppShare(c *Ctx) error {
	a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), c.Param("slug"))
	if err != nil {
		return err
	}
	if !s.appManaged(c, a) {
		return shareAuthorityErr
	}
	sh, err := s.Svc.RevokeShare(c.R.Context(), c.WS.ID, core.ShareTarget{ShareID: c.Param("sid"), AppID: a.ID})
	if err != nil {
		return err
	}
	s.auditShare(c, "app.unshare", sh, "", a.Slug)
	return c.OK(map[string]any{"revoked": sh.ID})
}

// auditShare writes an audit row in the home workspace and, when the recipient
// workspace is known, a second inbound row there (spec §8 test 8).
func (s *Server) auditShare(c *Ctx, action string, sh *core.Share, folderID, appSlug string) {
	meta := map[string]any{
		"share_id":     sh.ID,
		"subject_type": sh.SubjectType,
		"subject_id":   sh.SubjectID,
		"level":        sh.Level,
	}
	if folderID != "" {
		meta["folder_id"] = folderID
	}
	if appSlug != "" {
		meta["app"] = appSlug
	}
	target := folderID
	if appSlug != "" {
		target = appSlug
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", action, target, meta)
	recipientWS := ""
	switch sh.SubjectType {
	case "workspace":
		if sh.SubjectID != nil {
			recipientWS = *sh.SubjectID
		}
	case "user":
		if sh.SubjectID != nil {
			recipientWS = s.Svc.UserRecipientWorkspaceID(c.R.Context(), *sh.SubjectID)
		}
	}
	if recipientWS != "" && recipientWS != c.WS.ID {
		s.Svc.Audit(c.R.Context(), recipientWS, c.P.UserID, "", action+".inbound", c.WS.Slug, meta)
	}
}

// --- workspace sharing setting (off by default, spec D3) ---

func (s *Server) getSharingSettings(c *Ctx) error {
	return c.OK(map[string]any{"sharing_enabled": s.Svc.SharingEnabled(c.R.Context(), c.WS.ID)})
}

func (s *Server) putSharingSettings(c *Ctx) error {
	var in struct {
		SharingEnabled bool `json:"sharing_enabled"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.SetSharingEnabled(c.R.Context(), c.WS.ID, in.SharingEnabled); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "workspace.sharing.update", c.WS.Slug, map[string]any{"sharing_enabled": in.SharingEnabled})
	return c.OK(in)
}

// --- me: shared with me + pins ---

func (s *Server) meShared(c *Ctx) error {
	out, err := s.Svc.SharesForUser(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	if q := strings.ToLower(strings.TrimSpace(c.R.URL.Query().Get("q"))); q != "" {
		kept := out[:0]
		for _, sp := range out {
			if appMatches(q, sp.Slug, sp.Name, sp.FolderPath, sp.ViaName, sp.WorkspaceSlug) {
				kept = append(kept, sp)
			}
		}
		out = kept
	}
	return c.OK(out)
}

func (s *Server) listPins(c *Ctx) error {
	out, err := s.Svc.ListPins(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) setPin(c *Ctx) error {
	var in struct {
		AppID string `json:"app_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.SetPin(c.R.Context(), c.P.UserID, in.AppID); err != nil {
		return err
	}
	return c.OK(map[string]any{"pinned": in.AppID})
}

func (s *Server) clearPin(c *Ctx) error {
	if err := s.Svc.ClearPin(c.R.Context(), c.P.UserID, c.Param("app")); err != nil {
		return err
	}
	return c.OK(map[string]any{"unpinned": c.Param("app")})
}
