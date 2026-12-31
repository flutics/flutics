package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
)

// ExportInfo describes an export (view or action) of an app or dataset.
type ExportInfo struct {
	Name        string             `json:"name"`
	Kind        string             `json:"kind"`
	Visibility  string             `json:"visibility"`
	Description string             `json:"description,omitempty"`
	Columns     []*manifest.Column `json:"columns,omitempty"`
	ShareWith   []string           `json:"share_with,omitempty"`
	Grants      []GrantInfo        `json:"grants"`
	Importers   []Ref              `json:"importers"`
}

// ImportInfo describes one import of an app and whether access is granted.
type ImportInfo struct {
	Ref        string  `json:"ref"`
	App        string  `json:"app"`
	AppName    string  `json:"app_name"`
	Export     string  `json:"export"`
	Kind       string  `json:"kind"`
	Visibility string  `json:"visibility"`
	Status     string  `json:"status"` // approved | pending | revoked | denied
	Via        string  `json:"via"`    // public | app | workspace | ""
	GrantID    *string `json:"grant_id,omitempty"`
}

// GrantInfo is a data-sharing grant from an exporter to an app or workspace.
type GrantInfo struct {
	ID           string     `json:"id"`
	ExporterID   string     `json:"exporter_id"`
	ExporterSlug string     `json:"exporter"`
	ExporterName string     `json:"exporter_name"`
	ExporterWS   string     `json:"exporter_workspace"`
	ExportName   string     `json:"export"`
	Visibility   string     `json:"visibility"`
	TargetType   string     `json:"target_type"`
	TargetSlug   string     `json:"target"`
	TargetName   string     `json:"target_name"`
	Status       string     `json:"status"`
	Source       string     `json:"source"`
	RequestedBy  string     `json:"requested_by"`
	RequestedAt  time.Time  `json:"requested_at"`
	DecidedBy    string     `json:"decided_by"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
	CanDecide    bool       `json:"can_decide"`
}

type querier = rbac.Querier

// exportOf loads an export definition from an app's live manifest.
func exportOf(ctx context.Context, q querier, appID, name string) (*manifest.Export, *manifest.Manifest, error) {
	var mj []byte
	if err := q.QueryRow(ctx, `select v.manifest from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, appID).Scan(&mj); err != nil {
		return nil, nil, err
	}
	m, err := manifest.FromJSON(mj)
	if err != nil {
		return nil, nil, err
	}
	return m.Export(name), m, nil
}

// accessVia decides whether an importer may use an export:
//
//	private   -> never
//	public    -> any app in the exporter's workspace; other workspaces need a grant
//	protected -> an approved grant to the importing app or its workspace
func accessVia(ctx context.Context, q querier, exporterID, exporterWS string, e *manifest.Export, importerSlug, importerWS, importerWSSlug string) (string, *string, string, error) {
	if e == nil || e.Visibility == manifest.Private {
		return "", nil, "denied", nil
	}
	if e.Visibility == manifest.Public && exporterWS == importerWS {
		return "public", nil, "approved", nil
	}
	var id, ttype, status string
	err := q.QueryRow(ctx, `select id, target_type, status from flutics.data_grants
		where exporter_app_id = $1 and export_name = $2 and ((target_type = 'app' and target_slug = $3) or (target_type = 'workspace' and target_slug = $4))
		order by (status = 'approved') desc, (status = 'pending') desc limit 1`, exporterID, e.Name, importerSlug, importerWSSlug).Scan(&id, &ttype, &status)
	if noRows(err) {
		return "", nil, "denied", nil
	}
	if err != nil {
		return "", nil, "", err
	}
	via, gid, st := grantAccess(id, ttype, status)
	return via, gid, st, nil
}

func importAllowed(ctx context.Context, q querier, exporter *AppInfo, e *manifest.Export, importerSlug, importerWS, importerWSSlug string) (bool, error) {
	_, _, st, err := accessVia(ctx, q, exporter.ID, exporter.WorkspaceID, e, importerSlug, importerWS, importerWSSlug)
	return st == "approved", err
}

// canApproveFor: the exporting app's owner (creator or a member of an owner group)
// or a workspace admin (workspaces:update) of the exporter's workspace.
func (s *Service) canApproveFor(ctx context.Context, q querier, exporter *AppInfo, userID string) bool {
	if userID == "" {
		return false
	}
	if exporter.CreatedBy != nil && *exporter.CreatedBy == userID {
		return true
	}
	perms, err := rbac.Effective(ctx, q, userID, exporter.WorkspaceID)
	if err == nil && perms.Has(rbac.WorkspacesUpdate) {
		return true
	}
	_, m, err := exportOf(ctx, q, exporter.ID, "")
	if err != nil || m == nil {
		return false
	}
	for _, o := range m.Owners {
		if g, ok := strings.CutPrefix(o, "group:"); ok {
			var in bool
			q.QueryRow(ctx, `select exists(select 1 from flutics.group_members gm join flutics.groups gr on gr.id = gm.group_id
				where gm.user_id = $1 and gr.workspace_id = $2 and gr.slug = $3)`, userID, exporter.WorkspaceID, g).Scan(&in)
			if in {
				return true
			}
		}
	}
	return false
}

// syncManifestGrants approves share_with targets declared by the exporter and
// revokes manifest-sourced grants that are no longer declared.
func (s *Service) syncManifestGrants(ctx context.Context, q querier, appID string, m *manifest.Manifest, actorID string) error {
	var appOrg string
	if err := q.QueryRow(ctx, `select org_id::text from flutics.apps where id = $1`, appID).Scan(&appOrg); err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, e := range m.AllExports() {
		if e.Visibility != manifest.Protected {
			continue
		}
		for _, t := range e.ShareWith {
			typ, slug, _ := strings.Cut(t, ":")
			declared[e.Name+"|"+typ+"|"+slug] = true
			if _, err := q.Exec(ctx, `insert into flutics.data_grants(org_id, exporter_app_id, export_name, target_type, target_slug, status, source, requested_by, decided_by, decided_at)
				values ($1,$2,$3,$4,$5,'approved','manifest',$6,$6,now())
				on conflict (exporter_app_id, export_name, target_type, target_slug) do update set status = 'approved', source = 'manifest',
				  decided_by = excluded.decided_by, decided_at = now()`, appOrg, appID, e.Name, typ, slug, nullable(actorID)); err != nil {
				return err
			}
		}
	}
	rows, err := q.Query(ctx, `select id, export_name, target_type, target_slug from flutics.data_grants where exporter_app_id = $1 and source = 'manifest' and status = 'approved'`, appID)
	if err != nil {
		return err
	}
	stale := []string{}
	for rows.Next() {
		var id, en, tt, ts string
		rows.Scan(&id, &en, &tt, &ts)
		if !declared[en+"|"+tt+"|"+ts] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	for _, id := range stale {
		if _, err := q.Exec(ctx, `update flutics.data_grants set status = 'revoked', decided_at = now(), decided_by = $2 where id = $1`, id, nullable(actorID)); err != nil {
			return err
		}
	}
	return nil
}

// withExporterRole runs fn as the exporter app's runtime role (export view owner).
func withExporterRole(ctx context.Context, q querier, exSchema string, fn func() error) error {
	exR := manifest.QuoteIdent(exSchema + "_rt")
	if _, err := q.Exec(ctx, fmt.Sprintf("grant %s to current_user", exR)); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "set local role "+exR); err != nil {
		return err
	}
	err := fn()
	if _, rrErr := q.Exec(ctx, "reset role"); rrErr != nil && err == nil {
		return rrErr
	}
	return err
}

// syncImporterPrivileges grants SELECT on each allowed imported view to the
// importer's runtime role and revokes it otherwise. Views are the only cross-app
// database privilege; writes always go through the exporter's actions.
func syncImporterPrivileges(ctx context.Context, q querier, importerID string) error {
	var slug, wsID, wsSlug, schema string
	if err := q.QueryRow(ctx, `select a.slug, a.workspace_id, w.slug, a.schema_name from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where a.id = $1`, importerID).
		Scan(&slug, &wsID, &wsSlug, &schema); err != nil {
		return err
	}
	rtRole := manifest.QuoteIdent(schema + "_rt")
	ownerRole := manifest.QuoteIdent(schema + "_own")
	var ownerRoleExists bool
	if err := q.QueryRow(ctx, `select exists(select 1 from pg_roles where rolname = $1)`, schema+"_own").Scan(&ownerRoleExists); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `select i.exporter_app_id, i.export_name, i.kind, a.workspace_id, a.schema_name from flutics.app_imports i
		join flutics.apps a on a.id = i.exporter_app_id where i.importer_app_id = $1`, importerID)
	if err != nil {
		return err
	}
	type imp struct{ exID, name, kind, exWS, exSchema string }
	list := []imp{}
	for rows.Next() {
		var x imp
		rows.Scan(&x.exID, &x.name, &x.kind, &x.exWS, &x.exSchema)
		list = append(list, x)
	}
	rows.Close()
	for _, x := range list {
		if x.kind != "view" {
			continue
		}
		e, _, err := exportOf(ctx, q, x.exID, x.name)
		if err != nil {
			return err
		}
		_, _, st, err := accessVia(ctx, q, x.exID, x.exWS, e, slug, wsID, wsSlug)
		if err != nil {
			return err
		}
		xs := manifest.QuoteIdent("exports_" + x.exSchema)
		view := xs + "." + manifest.QuoteIdent(x.name)
		var exists bool
		q.QueryRow(ctx, `select to_regclass($1) is not null`, "exports_"+x.exSchema+"."+x.name).Scan(&exists)
		if !exists {
			continue
		}
		var migrator string
		if err := q.QueryRow(ctx, `select current_user`).Scan(&migrator); err != nil {
			return err
		}
		mig := manifest.QuoteIdent(migrator)
		// The migrator owns the schema; as the exporter role this grant only warns and does nothing.
		if st == "approved" {
			if _, err := q.Exec(ctx, fmt.Sprintf("grant usage on schema %s to %s", xs, rtRole)); err != nil {
				return err
			}
			if ownerRoleExists {
				if _, err := q.Exec(ctx, fmt.Sprintf("grant usage on schema %s to %s", xs, ownerRole)); err != nil {
					return err
				}
			}
		}
		if err := withExporterRole(ctx, q, x.exSchema, func() error {
			if st == "approved" {
				if _, err := q.Exec(ctx, fmt.Sprintf("grant select on %s to %s", view, rtRole)); err != nil {
					return err
				}
				if ownerRoleExists {
					if _, err := q.Exec(ctx, fmt.Sprintf("grant select on %s to %s", view, ownerRole)); err != nil {
						return err
					}
					return nil
				}
				// Apps not republished yet: hooks still run as the migrator.
				if _, err := q.Exec(ctx, fmt.Sprintf("grant select on %s to %s", view, mig)); err != nil {
					return err
				}
				return nil
			}
			if _, err := q.Exec(ctx, fmt.Sprintf("revoke all on %s from %s", view, rtRole)); err != nil {
				return err
			}
			if ownerRoleExists {
				if _, err := q.Exec(ctx, fmt.Sprintf("revoke all on %s from %s", view, ownerRole)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// grantExportRead lets role read one export view.
func grantExportRead(ctx context.Context, q querier, exporterID, export, role string) error {
	var schema string
	if err := q.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, exporterID).Scan(&schema); err != nil {
		return err
	}
	xs, R := manifest.QuoteIdent("exports_"+schema), manifest.QuoteIdent(role)
	if _, err := q.Exec(ctx, fmt.Sprintf("grant usage on schema %s to %s", xs, R)); err != nil {
		return err
	}
	return withExporterRole(ctx, q, schema, func() error {
		_, err := q.Exec(ctx, fmt.Sprintf("grant select on %s.%s to %s", xs, manifest.QuoteIdent(export), R))
		return err
	})
}

// revokeExportGrants removes every non-owner grant on an app's export views.
// Views survive republishes, so grants to apps that no longer import them would too.
func revokeExportGrants(ctx context.Context, q querier, exporterID string) error {
	var schema string
	if err := q.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, exporterID).Scan(&schema); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `select distinct c.relname, r.rolname from pg_class c
		join pg_namespace n on n.oid = c.relnamespace
		cross join lateral aclexplode(c.relacl) x
		join pg_roles r on r.oid = x.grantee
		where n.nspname = $1 and c.relkind = 'v' and x.grantee <> c.relowner`, "exports_"+schema)
	if err != nil {
		return err
	}
	revokes := []string{}
	for rows.Next() {
		var view, role string
		if err := rows.Scan(&view, &role); err != nil {
			rows.Close()
			return err
		}
		revokes = append(revokes, fmt.Sprintf("revoke all on %s.%s from %s",
			manifest.QuoteIdent("exports_"+schema), manifest.QuoteIdent(view), manifest.QuoteIdent(role)))
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(revokes) == 0 {
		return err
	}
	return withExporterRole(ctx, q, schema, func() error {
		for _, sql := range revokes {
			if _, err := q.Exec(ctx, sql); err != nil {
				return err
			}
		}
		return nil
	})
}

func syncExporterPrivileges(ctx context.Context, q querier, exporterID string) error {
	if err := revokeExportGrants(ctx, q, exporterID); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `select distinct importer_app_id from flutics.app_imports where exporter_app_id = $1`, exporterID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := syncImporterPrivileges(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

const grantSelect = `select g.id, a.id, a.slug, a.name, w.slug, g.export_name, g.target_type, g.target_slug,
	coalesce(case g.target_type when 'app' then (select name from flutics.apps where slug = g.target_slug and workspace_id = a.workspace_id) else (select name from flutics.workspaces where slug = g.target_slug) end, g.target_slug),
	g.status, g.source, coalesce(ru.name, ''), g.requested_at, coalesce(du.name, ''), g.decided_at
	from flutics.data_grants g
	join flutics.apps a on a.id = g.exporter_app_id
	join flutics.workspaces w on w.id = a.workspace_id
	left join flutics.users ru on ru.id = g.requested_by
	left join flutics.users du on du.id = g.decided_by`

func scanGrants(ctx context.Context, q querier, where string, args ...any) ([]GrantInfo, error) {
	rows, err := q.Query(ctx, grantSelect+" "+where+" order by g.requested_at desc, g.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GrantInfo{}
	for rows.Next() {
		var g GrantInfo
		if err := rows.Scan(&g.ID, &g.ExporterID, &g.ExporterSlug, &g.ExporterName, &g.ExporterWS, &g.ExportName, &g.TargetType, &g.TargetSlug,
			&g.TargetName, &g.Status, &g.Source, &g.RequestedBy, &g.RequestedAt, &g.DecidedBy, &g.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// fillSharing populates exports (with grants and importers) and imports (with access status).
func (s *Service) fillSharing(ctx context.Context, a *AppInfo) error {
	return s.fillSharingAll(ctx, []*AppInfo{a})
}

// grantAccess maps a data_grants row to accessVia's result.
func grantAccess(id, ttype, status string) (string, *string, string) {
	if status == "approved" {
		return ttype, &id, status
	}
	return "", &id, status
}

// fillSharingAll is fillSharing for many apps in a constant number of queries.
func (s *Service) fillSharingAll(ctx context.Context, apps []*AppInfo) error {
	if len(apps) == 0 {
		return nil
	}
	ids := make([]string, len(apps))
	for i, a := range apps {
		ids[i] = a.ID
	}
	grants, err := scanGrants(ctx, s.DB, "where g.exporter_app_id = any($1::uuid[])", ids)
	if err != nil {
		return err
	}
	grantsByApp := map[string][]GrantInfo{}
	for _, g := range grants {
		grantsByApp[g.ExporterID] = append(grantsByApp[g.ExporterID], g)
	}
	irows, err := s.DB.Query(ctx, `select i.exporter_app_id::text, i.export_name, a.id, a.name from flutics.app_imports i join flutics.apps a on a.id = i.importer_app_id
		where i.exporter_app_id = any($1::uuid[]) order by a.name`, ids)
	if err != nil {
		return err
	}
	type key struct{ app, export string }
	importers := map[key][]Ref{}
	for irows.Next() {
		var k key
		var r Ref
		irows.Scan(&k.app, &k.export, &r.ID, &r.Name)
		importers[k] = append(importers[k], r)
	}
	irows.Close()
	for _, a := range apps {
		for i := range a.Exports {
			e := &a.Exports[i]
			e.Grants = []GrantInfo{}
			for _, g := range grantsByApp[a.ID] {
				if g.ExportName == e.Name {
					e.Grants = append(e.Grants, g)
				}
			}
			e.Importers = importers[key{a.ID, e.Name}]
			if e.Importers == nil {
				e.Importers = []Ref{}
			}
		}
		a.Imports = []ImportInfo{}
	}
	rows, err := s.DB.Query(ctx, `select i.importer_app_id::text, i.export_name, i.kind, e.id::text, e.slug, e.name, e.workspace_id::text from flutics.app_imports i
		join flutics.apps e on e.id = i.exporter_app_id where i.importer_app_id = any($1::uuid[]) order by e.name, i.export_name`, ids)
	if err != nil {
		return err
	}
	type row struct{ importer, name, kind, exID, exSlug, exName, exWS string }
	list := []row{}
	exporterIDs := []string{}
	seen := map[string]bool{}
	for rows.Next() {
		var r row
		rows.Scan(&r.importer, &r.name, &r.kind, &r.exID, &r.exSlug, &r.exName, &r.exWS)
		list = append(list, r)
		if !seen[r.exID] {
			seen[r.exID] = true
			exporterIDs = append(exporterIDs, r.exID)
		}
	}
	rows.Close()
	if len(list) == 0 {
		return nil
	}
	manifests := map[string]*manifest.Manifest{}
	mrows, err := s.DB.Query(ctx, `select a.id::text, v.manifest from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id
		where a.id = any($1::uuid[])`, exporterIDs)
	if err != nil {
		return err
	}
	for mrows.Next() {
		var id string
		var mj []byte
		if err := mrows.Scan(&id, &mj); err != nil {
			mrows.Close()
			return err
		}
		m, err := manifest.FromJSON(mj)
		if err != nil {
			mrows.Close()
			return err
		}
		manifests[id] = m
	}
	mrows.Close()
	type grantRow struct{ exporter, export, id, ttype, target, status string }
	grows, err := s.DB.Query(ctx, `select exporter_app_id::text, export_name, id::text, target_type, target_slug, status from flutics.data_grants
		where exporter_app_id = any($1::uuid[])`, exporterIDs)
	if err != nil {
		return err
	}
	dataGrants := []grantRow{}
	for grows.Next() {
		var g grantRow
		grows.Scan(&g.exporter, &g.export, &g.id, &g.ttype, &g.target, &g.status)
		dataGrants = append(dataGrants, g)
	}
	grows.Close()
	byID := map[string]*AppInfo{}
	for _, a := range apps {
		byID[a.ID] = a
	}
	for _, r := range list {
		a := byID[r.importer]
		var e *manifest.Export
		if m := manifests[r.exID]; m != nil {
			e = m.Export(r.name)
		}
		ii := ImportInfo{Ref: r.exSlug + "." + r.name, App: r.exSlug, AppName: r.exName, Export: r.name, Kind: r.kind}
		if e != nil {
			ii.Visibility = e.Visibility
		}
		// Same rules as accessVia, answered from the prefetched grants.
		switch {
		case e == nil || e.Visibility == manifest.Private:
			ii.Status = "denied"
		case e.Visibility == manifest.Public && r.exWS == a.WorkspaceID:
			ii.Via, ii.Status = "public", "approved"
		default:
			ii.Status = "denied"
			best := 3
			for _, g := range dataGrants {
				if g.exporter != r.exID || g.export != e.Name ||
					!(g.ttype == "app" && g.target == a.Slug || g.ttype == "workspace" && g.target == a.WorkspaceSlug) {
					continue
				}
				rank := 2
				switch g.status {
				case "approved":
					rank = 0
				case "pending":
					rank = 1
				}
				if rank < best {
					best = rank
					ii.Via, ii.GrantID, ii.Status = grantAccess(g.id, g.ttype, g.status)
				}
			}
		}
		a.Imports = append(a.Imports, ii)
	}
	return nil
}

// ListGrants returns grants relevant to a workspace: exports of its apps and
// datasets, and grants targeting its apps or the workspace itself.
func (s *Service) ListGrants(ctx context.Context, wsID, wsSlug, userID string) ([]GrantInfo, error) {
	gs, err := scanGrants(ctx, s.DB, `where a.workspace_id = $1 or (g.target_type = 'workspace' and g.target_slug = $2)
		or (g.target_type = 'app' and g.target_slug in (select slug from flutics.apps where workspace_id = $1))`, wsID, wsSlug)
	if err != nil {
		return nil, err
	}
	cache := map[string]bool{}
	for i := range gs {
		g := &gs[i]
		if e, _, err := exportOf(ctx, s.DB, g.ExporterID, g.ExportName); err == nil && e != nil {
			g.Visibility = e.Visibility
		}
		ok, seen := cache[g.ExporterID]
		if !seen {
			if ex, err := s.appInfoByID(ctx, g.ExporterID); err == nil {
				ok = s.canApproveFor(ctx, s.DB, ex, userID)
			}
			cache[g.ExporterID] = ok
		}
		g.CanDecide = ok
	}
	return gs, nil
}

// DecideGrant approves or revokes a grant. Only the exporter's owner or an admin
// of the exporter's workspace may decide.
func (s *Service) DecideGrant(ctx context.Context, grantID, userID, status string) error {
	if status != "approved" && status != "revoked" {
		return errf(400, "status must be approved or revoked")
	}
	var exporterID string
	err := s.DB.QueryRow(ctx, `select g.exporter_app_id from flutics.data_grants g where g.id = $1`, grantID).Scan(&exporterID)
	if noRows(err) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	ex, err := s.appInfoByID(ctx, exporterID)
	if err != nil {
		return err
	}
	if !s.canApproveFor(ctx, s.DB, ex, userID) {
		return errf(403, "only the owner of %s or a workspace admin can decide this grant", ex.Name)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `update flutics.data_grants set status = $2, decided_by = $3, decided_at = now() where id = $1`, grantID, status, userID); err != nil {
		return err
	}
	if err := syncExporterPrivileges(ctx, tx, ex.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Audit(ctx, ex.WorkspaceID, userID, "", "grant."+status, grantID, nil)
	return nil
}

// ShareExport creates an approved grant from an export to an app or workspace.
func (s *Service) ShareExport(ctx context.Context, exporterID, exportName, target, userID string) (string, error) {
	ex, err := s.appInfoByID(ctx, exporterID)
	if err != nil {
		return "", err
	}
	if !s.canApproveFor(ctx, s.DB, ex, userID) {
		return "", errf(403, "only the owner of %s or a workspace admin can share its data", ex.Name)
	}
	e, _, err := exportOf(ctx, s.DB, ex.ID, exportName)
	if err != nil {
		return "", err
	}
	if e == nil {
		return "", errf(404, "%s has no export named %q", ex.Name, exportName)
	}
	if e.Visibility == manifest.Private {
		return "", errf(400, "private exports cannot be shared")
	}
	typ, slug, ok := strings.Cut(target, ":")
	if !ok || (typ != "app" && typ != "workspace") || slug == "" {
		return "", errf(400, "target must be app:<slug> or workspace:<slug>")
	}
	var exists bool
	if typ == "app" {
		s.DB.QueryRow(ctx, `select exists(select 1 from flutics.apps where slug = $1 and workspace_id = $2)`, slug, ex.WorkspaceID).Scan(&exists)
	} else {
		s.DB.QueryRow(ctx, `select exists(select 1 from flutics.workspaces where slug = $1)`, slug).Scan(&exists)
	}
	if !exists {
		return "", errf(404, "unknown %s %q", typ, slug)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var id string
	var appOrg string
	if err := tx.QueryRow(ctx, `select org_id::text from flutics.apps where id = $1`, ex.ID).Scan(&appOrg); err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, `insert into flutics.data_grants(org_id, exporter_app_id, export_name, target_type, target_slug, status, source, requested_by, decided_by, decided_at)
		values ($1,$2,$3,$4,$5,'approved','admin',$6,$6,now())
		on conflict (exporter_app_id, export_name, target_type, target_slug) do update set status = 'approved', decided_by = excluded.decided_by, decided_at = now()
		returning id`, appOrg, ex.ID, exportName, typ, slug, userID).Scan(&id); err != nil {
		return "", err
	}
	if err := syncExporterPrivileges(ctx, tx, ex.ID); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}
