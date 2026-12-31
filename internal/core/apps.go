package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// AppInfo is catalog metadata for an app or dataset.
type AppInfo struct {
	ID            string                             `json:"id"`
	WorkspaceID   string                             `json:"workspace_id"`
	WorkspaceSlug string                             `json:"workspace"`
	Kind          string                             `json:"kind"`
	Slug          string                             `json:"slug"`
	Name          string                             `json:"name"`
	Description   string                             `json:"description"`
	Labels        map[string]manifest.LocalizedLabel `json:"labels,omitempty"`
	Category      string                             `json:"category"`
	Color         string                             `json:"color"`
	Version       string                             `json:"version"`
	VersionID     string                             `json:"version_id"`
	Toolchain     string                             `json:"toolchain"`
	PublishedAt   time.Time                          `json:"published_at"`
	CreatedBy     *string                            `json:"created_by,omitempty"`
	OwnerName     string                             `json:"owner_name"`
	RepoURL       *string                            `json:"repo_url,omitempty"`
	Tables        int                                `json:"tables"`
	Queries       int                                `json:"queries"`
	Actions       int                                `json:"actions"`
	Exports       []ExportInfo                       `json:"exports"`
	Imports       []ImportInfo                       `json:"imports"`
	URL           string                             `json:"url,omitempty"`
	PublicLink    string                             `json:"public_url,omitempty"`
	ContentURL    string                             `json:"content_url,omitempty"`
	FolderID      *string                            `json:"folder_id,omitempty"`
	FolderPath    string                             `json:"folder_path,omitempty"`
	CanManage     bool                               `json:"can_manage"`
	publicAccess  bool                               // manifest access.public, for fillAppLinksAll
}

// AppDetail adds the manifest and version history.
type AppDetail struct {
	AppInfo
	ManifestYAML string             `json:"manifest_yaml"`
	Manifest     *manifest.Manifest `json:"manifest"`
	Versions     []VersionInfo      `json:"versions"`
}

type VersionInfo struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"published_at"`
	Trigger     string    `json:"trigger"`
	GitSHA      *string   `json:"git_sha,omitempty"`
	GitRef      *string   `json:"git_ref,omitempty"`
	By          string    `json:"by"`
}

const appSelect = `select a.id, a.workspace_id, w.slug, a.kind, a.slug, a.name, a.description, a.category, a.color,
	v.version, v.id, v.toolchain, v.published_at, a.created_by, coalesce(u.name, ''), a.repo_url, a.folder_id, v.manifest
	from flutics.apps a
	join flutics.workspaces w on w.id = a.workspace_id
	join flutics.app_versions v on v.id = a.current_version_id
	left join flutics.users u on u.id = a.created_by`

func (s *Service) scanApps(ctx context.Context, rows pgx.Rows) ([]*AppInfo, error) {
	out, err := scanAppRows(rows)
	if err != nil {
		return nil, err
	}
	for _, a := range out {
		s.fillAppLinks(ctx, a)
	}
	return out, nil
}

// scanAppRows scans appSelect rows without the per-app link lookups.
func scanAppRows(rows pgx.Rows) ([]*AppInfo, error) {
	defer rows.Close()
	out := []*AppInfo{}
	for rows.Next() {
		a := &AppInfo{}
		var mj []byte
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.WorkspaceSlug, &a.Kind, &a.Slug, &a.Name, &a.Description, &a.Category, &a.Color,
			&a.Version, &a.VersionID, &a.Toolchain, &a.PublishedAt, &a.CreatedBy, &a.OwnerName, &a.RepoURL, &a.FolderID, &mj); err != nil {
			return nil, err
		}
		if m, err := manifest.FromJSON(mj); err == nil {
			a.Tables, a.Queries, a.Actions = len(m.Tables), len(m.Queries), len(m.Actions)
			a.Labels = m.Labels
			a.publicAccess = m.Access.Public
			a.Exports = []ExportInfo{}
			for _, e := range m.AllExports() {
				a.Exports = append(a.Exports, ExportInfo{Name: e.Name, Kind: e.Kind, Visibility: e.Visibility, Description: e.Description,
					Columns: e.Columns, ShareWith: e.ShareWith, Grants: []GrantInfo{}})
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListApps returns published apps and datasets in a workspace with sharing info.
func (s *Service) ListApps(ctx context.Context, wsID string) ([]*AppInfo, error) {
	rows, err := s.DB.Query(ctx, appSelect+` where a.workspace_id = $1 order by a.kind, a.name`, wsID)
	if err != nil {
		return nil, err
	}
	apps, err := scanAppRows(rows)
	if err != nil {
		return nil, err
	}
	s.fillAppLinksAll(ctx, wsID, apps)
	s.fillFolderPaths(ctx, wsID, apps)
	if err := s.fillSharingAll(ctx, apps); err != nil {
		return nil, err
	}
	return apps, nil
}

// fillFolderPaths is fillFolderPath for a workspace's apps with one folders query.
func (s *Service) fillFolderPaths(ctx context.Context, wsID string, apps []*AppInfo) {
	rows, err := s.DB.Query(ctx, `select id, parent_id, name from flutics.folders where workspace_id = $1`, wsID)
	if err != nil {
		return
	}
	defer rows.Close()
	type node struct {
		parent *string
		name   string
	}
	nodes := map[string]node{}
	for rows.Next() {
		var id string
		var n node
		if rows.Scan(&id, &n.parent, &n.name) == nil {
			nodes[id] = n
		}
	}
	for _, a := range apps {
		if a.FolderID == nil {
			continue
		}
		path := []*Folder{}
		for id, ok := a.FolderID, true; id != nil && ok && len(path) <= len(nodes); {
			var n node
			if n, ok = nodes[*id]; ok {
				path = append([]*Folder{{Name: n.name}}, path...)
				id = n.parent
			}
		}
		if len(path) > 0 {
			a.FolderPath = FolderPathString(path)
		}
	}
}

// fillFolderPath sets the display path for Apps in a folder ("A / B").
func (s *Service) fillFolderPath(ctx context.Context, a *AppInfo) {
	if a == nil || a.FolderID == nil {
		return
	}
	if path, err := s.FolderPath(ctx, a.WorkspaceID, *a.FolderID); err == nil {
		a.FolderPath = FolderPathString(path)
	}
}

// GetApp returns an app in a workspace by slug, with manifest and versions.
func (s *Service) GetApp(ctx context.Context, wsID WorkspaceID, slug AppSlug) (*AppDetail, error) {
	a, err := s.appBySlugInWorkspace(ctx, wsID, slug)
	if err != nil {
		return nil, err
	}
	if err := s.fillSharing(ctx, a); err != nil {
		return nil, err
	}
	d := &AppDetail{AppInfo: *a, Versions: []VersionInfo{}}
	var mj []byte
	if err := s.DB.QueryRow(ctx, `select manifest_yaml, manifest from flutics.app_versions where id = $1`, a.VersionID).Scan(&d.ManifestYAML, &mj); err != nil {
		return nil, err
	}
	d.Manifest, _ = manifest.FromJSON(mj)
	rows, err := s.DB.Query(ctx, `select v.version, v.published_at, v.trigger, v.git_sha, v.git_ref, coalesce(u.name,'') from flutics.app_versions v
		left join flutics.users u on u.id = v.published_by where v.app_id = $1 order by v.published_at desc limit 20`, a.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v VersionInfo
		rows.Scan(&v.Version, &v.PublishedAt, &v.Trigger, &v.GitSHA, &v.GitRef, &v.By)
		d.Versions = append(d.Versions, v)
	}
	return d, nil
}

// PublishInput describes a publish request (CLI, API, MCP, git, seed).
type PublishInput struct {
	WorkspaceID  string
	ManifestYAML []byte
	Bundle       []byte
	Force        bool
	DryRun       bool
	ActorID      string
	Perms        rbac.Set
	Trigger      string
	GitSHA       string
	GitRef       string
	RepoURL      string
	// Marketplace records the catalog source on the app in the publish transaction.
	Marketplace *MarketplaceSource
	// ExpectVersionID, when set, applies only if the app still is on that version.
	ExpectVersionID string
	// AllowRawSQL lets an instance admin publish hooks/migrate/post_migrate (never from MCP/git).
	AllowRawSQL bool
	// MarketplaceVerified is set only after marketplace.VerifyBundle on the publish bytes.
	MarketplaceVerified bool
}

// MarketplaceSource is the catalog listing version an app was installed from.
type MarketplaceSource struct{ Publisher, Listing, Version string }

// PublishResult reports the validation, plan and outcome.
type PublishResult struct {
	App        *AppInfo         `json:"app,omitempty"`
	Version    string           `json:"version"`
	Created    bool             `json:"created"`
	Applied    bool             `json:"applied"`
	Validation *manifest.Result `json:"validation"`
	Plan       *manifest.Plan   `json:"plan,omitempty"`
	Summary    []string         `json:"summary"`
	Imports    []ImportInfo     `json:"imports"`
}

func names(appID, wsID, schema string) manifest.Names {
	return manifest.Names{Schema: schema, ExportSchema: "exports_" + schema, Role: schema + "_rt", Owner: schema + "_own", WorkspaceID: wsID}
}

// Publish validates a manifest, plans and applies the migration, stores the
// bundle, registers the new version and updates data-sharing grants.
func (s *Service) Publish(ctx context.Context, in PublishInput) (res *PublishResult, err error) {
	err = retryCatalogConflict(ctx, func(last bool) error {
		res, err = s.publish(ctx, in, last)
		return err
	})
	return res, err
}

// publish is one attempt; last is false when a catalog conflict will be retried.
func (s *Service) publish(ctx context.Context, in PublishInput, last bool) (_ *PublishResult, retErr error) {
	m, err := manifest.Parse(in.ManifestYAML)
	if err != nil {
		return nil, &Error{Status: 422, Msg: err.Error()}
	}
	vr := manifest.Validate(m)
	res := &PublishResult{Validation: vr, Summary: []string{}, Imports: []ImportInfo{}}
	if !vr.OK() {
		return res, &Error{Status: 422, Msg: "manifest is invalid: " + vr.Error(), Detail: vr}
	}
	if len(m.Cache) > 0 && s.Cache == nil {
		return res, &Error{Status: 422, Msg: "cache needs Redis, and this server has no REDIS_URL"}
	}

	// Existing app?
	var appID, schema, kind string
	var curVersion *string
	err = s.DB.QueryRow(ctx, `select a.id, a.schema_name, a.kind, a.current_version_id from flutics.apps a where a.workspace_id = $1 and a.slug = $2`, in.WorkspaceID, m.Slug).
		Scan(&appID, &schema, &kind, &curVersion)
	exists := err == nil
	if err != nil && !noRows(err) {
		return nil, err
	}
	if exists && kind != m.Kind {
		return nil, errf(409, "%q is a %s; kind cannot change", m.Slug, kind)
	}
	if in.ExpectVersionID != "" && (!exists || curVersion == nil || *curVersion != in.ExpectVersionID) {
		return res, errf(409, "%q changed since it was read", m.Slug)
	}
	need := rbac.AppsCreate
	if exists {
		need = rbac.AppsUpdate
	}
	if m.Kind == "dataset" {
		need = rbac.WorkspacesUpdate // datasets are admin-owned
	}
	if !in.Perms.Has(need) {
		return nil, errf(403, "missing permission %s", need)
	}
	if m.Kind == "app" && len(in.Bundle) == 0 && !in.DryRun {
		return nil, errf(400, "an app bundle (dist/app.js) is required")
	}
	if m.Kind == "dataset" && len(in.Bundle) > 0 {
		return nil, errf(400, "datasets have no frontend bundle")
	}
	if len(in.Bundle) > 10<<20 {
		return nil, errf(413, "bundle exceeds 10 MB")
	}
	if !exists {
		if err := s.enforceWorkspaceAppsQuota(ctx, in.WorkspaceID); err != nil {
			return nil, err
		}
		var orgID string
		if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, in.WorkspaceID).Scan(&orgID); err != nil {
			return nil, err
		}
		if err := s.enforceOrgAppsQuota(ctx, orgID); err != nil {
			return nil, err
		}
		appID = newUUID()
		schema, err = AppSchemaName(appID)
		if err != nil {
			return nil, err
		}
	}

	var old *manifest.Manifest
	if exists && curVersion != nil {
		var mj []byte
		if err := s.DB.QueryRow(ctx, `select manifest from flutics.app_versions where id = $1`, *curVersion).Scan(&mj); err != nil {
			return nil, err
		}
		old, _ = manifest.FromJSON(mj)
	}

	// Resolve imports against exporters' live manifests.
	type resolved struct {
		ref      manifest.ImportRef
		exporter *AppInfo
		export   *manifest.Export
	}
	imports := []resolved{}
	for _, ref := range m.ParsedImports() {
		ex, err := s.appBySlugInWorkspace(ctx, WorkspaceID(in.WorkspaceID), AppSlug(ref.App))
		if err == ErrNotFound {
			other, oerr := s.slugUsedInOtherWorkspace(ctx, WorkspaceID(in.WorkspaceID), AppSlug(ref.App))
			if oerr != nil {
				return nil, oerr
			}
			if other {
				return res, errf(422, "import %s.%s: cannot import from an app in another workspace", ref.App, ref.Export)
			}
			return res, errf(422, "import %s.%s: no app named %q", ref.App, ref.Export, ref.App)
		} else if err != nil {
			return nil, err
		}
		em, err := s.liveManifest(ctx, ex.VersionID)
		if err != nil {
			return nil, err
		}
		e := em.Export(ref.Export)
		if e == nil {
			if em.Table(ref.Export) != nil {
				return res, errf(422, "import %s.%s: table %q is private to %s", ref.App, ref.Export, ref.Export, ex.Name)
			}
			return res, errf(422, "import %s.%s: %s has no export named %q", ref.App, ref.Export, ex.Name, ref.Export)
		}
		if e.Visibility == manifest.Private {
			return res, errf(422, "import %s.%s: export is private", ref.App, ref.Export)
		}
		imports = append(imports, resolved{ref, ex, e})
		warnOpenImport(vr, m, em, ref.App, e)
	}

	// Columns an aggregate or metric model declares for an import must match
	// the exporter's declared export columns, so a drift fails here, not as
	// a wrong number.
	for _, im := range imports {
		for _, decl := range m.ImportColumnDecls()[im.ref.Export] {
			for name, ty := range decl {
				var have *manifest.Column
				for _, c := range im.export.Columns {
					if c.Name == name {
						have = c
					}
				}
				if have == nil {
					return res, errf(422, "import %s.%s: no declared column %q (the export declares columns %s)", im.ref.App, im.ref.Export, name, exportColumnNames(im.export))
				}
				if a, _ := manifest.PGType(have.Type); a != mustPGType(ty) {
					return res, errf(422, "import %s.%s: column %q is %s, not %s", im.ref.App, im.ref.Export, name, have.Type, ty)
				}
			}
		}
	}

	// External connections must be registered in the workspace.
	if err := s.checkConnections(ctx, in.WorkspaceID, m); err != nil {
		return res, err
	}
	if err := s.checkSecrets(ctx, in.WorkspaceID, m); err != nil {
		return res, err
	}

	// Version.
	manifestVersion := m.Version
	version := manifestVersion
	var latest string
	if exists {
		s.DB.QueryRow(ctx, `select version from flutics.app_versions where app_id = $1 order by published_at desc limit 1`, appID).Scan(&latest)
		var taken bool
		s.DB.QueryRow(ctx, `select exists(select 1 from flutics.app_versions where app_id = $1 and version = $2)`, appID, version).Scan(&taken)
		// A version already published auto-bumps (redeploys); a new one below the newest is a downgrade.
		if manifestVersion != "" && !taken && semverLess(manifestVersion, latest) {
			return res, errf(409, "version %s is older than the published %s", manifestVersion, latest)
		}
		if version == "" || taken {
			base := latest
			if semverLess(latest, version) {
				base = version
			}
			version = bumpPatch(base)
		}
	} else if version == "" {
		version = "0.1.0"
	}
	res.Version = version
	fromVersion := ""
	if exists && curVersion != nil {
		_ = s.DB.QueryRow(ctx, `select version from flutics.app_versions where id = $1`, *curVersion).Scan(&fromVersion)
	}

	n := names(appID, in.WorkspaceID, schema)
	plan := manifest.BuildPlan(old, m, n)
	res.Plan = plan
	res.Summary = plan.Summary()
	rawSQLMeta := map[string]any{}
	if !in.DryRun {
		authBy, authErr := s.authorizeRawSQLPublish(ctx, in, m)
		if authErr != nil {
			if e, ok := AsError(authErr); ok {
				s.auditPublishFailure(ctx, in.WorkspaceID, in.ActorID, m.Slug, fromVersion, version, e, map[string]any{"raw_sql_sha256": rawSQLSHA256(m)})
			}
			return res, authErr
		}
		if authBy != "" {
			rawSQLMeta["raw_sql_sha256"] = rawSQLSHA256(m)
			rawSQLMeta["raw_sql_authorized_by"] = authBy
		}
	}
	if in.DryRun {
		if exists {
			app, err := s.appBySlugInWorkspace(ctx, WorkspaceID(in.WorkspaceID), AppSlug(m.Slug))
			if err != nil {
				return nil, err
			}
			if err := s.fillSharing(ctx, app); err != nil {
				return nil, err
			}
			app.CanManage = canManageApp(app, in.ActorID, in.Perms)
			res.App = app
		}
		return res, nil
	}
	if plan.Destructive && !in.Force {
		if exists {
			if err := s.guardExportPlan(ctx, appID, plan); err != nil {
				return res, err
			}
		}
		return res, &Error{Status: 409, Msg: "the migration plan contains destructive changes; review it and publish with --force", Detail: res}
	}

	writeOrg, err := s.publishWriteOrg(ctx, in.WorkspaceID)
	if err != nil {
		return nil, err
	}

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		tx.Rollback(ctx)
		if in.DryRun || retErr == nil || (!last && catalogConflict(retErr)) {
			return
		}
		e, ok := AsError(retErr)
		if !ok { // raw DB/internal failure: keep the audit row, not the driver text
			e = &Error{Status: 500, Msg: "internal error"}
		}
		s.auditPublishFailure(ctx, in.WorkspaceID, in.ActorID, m.Slug, fromVersion, version, e, rawSQLMeta)
	}()
	if s.Cfg.Cell.Mode {
		if err := SetOrgLocal(ctx, tx, org.ID(writeOrg)); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "app_publish:"+in.WorkspaceID+"/"+m.Slug); err != nil {
		return nil, err
	}
	if exists {
		var liveCur *string
		if err := tx.QueryRow(ctx, `select current_version_id from flutics.apps where id = $1`, appID).Scan(&liveCur); err != nil {
			if noRows(err) { // deleted since it was read
				return res, errf(409, "%q changed since it was read", m.Slug)
			}
			return nil, err
		}
		if (curVersion == nil) != (liveCur == nil) || (curVersion != nil && liveCur != nil && *curVersion != *liveCur) {
			return res, errf(409, "%q changed since it was read", m.Slug)
		}
	}
	var bundleKey, bundleSum *string
	pgStore := storage.IsPostgres(s.Store)
	storeBundle := len(in.Bundle) > 0 && !pgStore
	if len(in.Bundle) > 0 {
		k := fmt.Sprintf("%s/%s/app.js", appID, version)
		if pgStore {
			if err := putBlobTx(ctx, tx, writeOrg, k, in.Bundle, "text/javascript"); err != nil {
				return nil, errf(422, "store bundle: %v", pgMessage(err))
			}
		}
		sum := sha256.Sum256(in.Bundle)
		h := hex.EncodeToString(sum[:])
		bundleKey, bundleSum = &k, &h
	}
	var wsSlug string
	if err := tx.QueryRow(ctx, `select slug from flutics.workspaces where id = $1`, in.WorkspaceID).Scan(&wsSlug); err != nil {
		return nil, err
	}
	if !exists {
		contentPath, err := AllocContentPath(ctx, tx, WorkspaceID(in.WorkspaceID), wsSlug, AppSlug(m.Slug))
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `insert into flutics.apps(id, workspace_id, org_id, kind, slug, name, schema_name, content_path, created_by) values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			appID, in.WorkspaceID, writeOrg, m.Kind, m.Slug, m.Name, schema, contentPath, nullable(in.ActorID)); err != nil {
			if isUnique(err) {
				return nil, errf(409, "slug %q is taken", m.Slug)
			}
			return nil, err
		}
		if err := s.ensureAppAudienceTx(ctx, tx, appID, writeOrg); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf(`set local search_path = %s, flutics_rt, pg_catalog`, manifest.QuoteIdent(schema))); err != nil {
		return nil, err
	}
	tx.Exec(ctx, `set local lock_timeout = '10s'`)
	exportImporterIDs := []string{}
	seenExporter := map[string]bool{}
	for _, im := range imports {
		if im.export.Kind != "view" || seenExporter[im.exporter.ID] {
			continue
		}
		seenExporter[im.exporter.ID] = true
		exportImporterIDs = append(exportImporterIDs, im.exporter.ID)
	}
	deps, err := exportDependents(ctx, tx, n.ExportSchema)
	if err != nil {
		return nil, err
	}
	// Hooks may redefine what a view reads, so free every export view nothing
	// depends on; the export steps recreate it.
	if old != nil && slices.ContainsFunc(plan.Steps, func(st manifest.Step) bool { return st.Op == "migrate_data" || st.Op == "rename_table" }) {
		for _, e := range old.AllExports() {
			if e.Kind != "view" || slices.ContainsFunc(deps, func(d exportDependent) bool { return d.export == e.Name }) {
				continue
			}
			if _, err := tx.Exec(ctx, "drop view if exists "+manifest.QuoteIdent(n.ExportSchema)+"."+manifest.QuoteIdent(e.Name)); err != nil {
				return nil, err
			}
		}
	}
	// Defer post_import_hooks only when this app imports exports; otherwise run them
	// in plan order so hook-created objects exist before create_export_view steps.
	deferPostImportHooks := len(imports) > 0
	var postImport []manifest.Step
	for _, st := range plan.Steps {
		if st.Op == "post_import_hooks" && deferPostImportHooks {
			postImport = append(postImport, st)
			continue
		}
		if len(exportImporterIDs) > 0 && st.Op == "migrate_data" && strings.HasSuffix(st.Target, " hooks") {
			if err := setImportSearchPath(ctx, tx, schema, exportImporterIDs); err != nil {
				return nil, err
			}
		}
		if err := execPlanStep(ctx, tx, st, n); err != nil {
			msg := fmt.Sprintf("migration step %s %s failed: %v", st.Op, st.Target, pgMessage(err))
			if st.Op == "release_export_view" || st.Op == "drop_export_view" {
				// The tx is aborted, so look the importers up outside it.
				if slugs, e := s.exportImporterSlugs(ctx, s.DB, appID, st.Target); e == nil && len(slugs) > 0 {
					msg += "; imported by app(s): " + strings.Join(slugs, ", ")
				}
			}
			return res, &Error{Status: 422, Msg: msg, Detail: res}
		}
		if st.Op == "setup" { // the owner role exists now; its hooks may read approved imports
			for _, im := range imports {
				if im.export.Kind != "view" {
					continue
				}
				allowed, err := importAllowed(ctx, tx, im.exporter, im.export, m.Slug, in.WorkspaceID, wsSlug)
				if err != nil {
					return nil, err
				}
				if allowed {
					if err := grantExportRead(ctx, tx, im.exporter.ID, im.ref.Export, n.Owner); err != nil {
						return nil, err
					}
				}
			}
		}
		if len(exportImporterIDs) > 0 && st.Op == "migrate_data" && strings.HasSuffix(st.Target, " hooks") {
			if _, err := tx.Exec(ctx, fmt.Sprintf(`set local search_path = %s, flutics_rt, pg_catalog`, manifest.QuoteIdent(schema))); err != nil {
				return nil, err
			}
		}
	}
	mj, _ := json.Marshal(m)
	var versionID string
	if err := tx.QueryRow(ctx, `insert into flutics.app_versions(app_id, org_id, version, manifest, manifest_yaml, bundle_key, bundle_sha256, toolchain, git_sha, git_ref, trigger, published_by)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) returning id`, appID, writeOrg, version, mj, string(in.ManifestYAML), bundleKey, bundleSum, m.Toolchain,
		nullable(in.GitSHA), nullable(in.GitRef), orDefault(in.Trigger, "api"), nullable(in.ActorID)).Scan(&versionID); err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, `update flutics.apps set current_version_id = $2, name = $3, description = $4, category = $5, color = $6,
		repo_url = coalesce($7, repo_url), updated_at = now() where id = $1 and ($8 = '' or current_version_id::text = $8)`,
		appID, versionID, m.Name, m.Description, m.Category, m.Color, nullable(in.RepoURL), in.ExpectVersionID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 { // published or deleted while we were migrating
		return res, errf(409, "%q changed since it was read", m.Slug)
	}
	if mp := in.Marketplace; mp != nil {
		if _, err := tx.Exec(ctx, `update flutics.apps set marketplace_publisher = $2, marketplace_listing = $3, marketplace_version = $4,
			marketplace_installed_by = nullif($5, '')::uuid where id = $1`, appID, mp.Publisher, mp.Listing, mp.Version, in.ActorID); err != nil {
			return nil, err
		}
	}
	pj, _ := json.Marshal(plan)
	if _, err := tx.Exec(ctx, `insert into flutics.migrations(app_id, version_id, plan, destructive, forced, applied_by) values ($1,$2,$3,$4,$5,$6)`,
		appID, versionID, pj, plan.Destructive, in.Force, nullable(in.ActorID)); err != nil {
		return nil, err
	}

	// Data sharing: grants declared by this app's exports (share_with) are approved by publishing.
	if err := s.syncManifestGrants(ctx, tx, appID, m, in.ActorID); err != nil {
		return nil, err
	}
	if err := s.syncSubscriptions(ctx, tx, writeOrg, in.WorkspaceID, appID, m, in.ActorID, in.Perms); err != nil {
		return nil, err
	}
	if err := s.syncSchedules(ctx, tx, writeOrg, in.WorkspaceID, appID, m, in.ActorID, in.Perms); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `delete from flutics.app_imports where importer_app_id = $1 returning exporter_app_id, export_name`, appID)
	if err != nil {
		return nil, err
	}
	oldImports, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ExporterID, Export string }])
	if err != nil {
		return nil, err
	}
	for _, im := range imports {
		if _, err := tx.Exec(ctx, `insert into flutics.app_imports(importer_app_id, exporter_app_id, export_name, kind, org_id) values ($1,$2,$3,$4,$5)`,
			appID, im.exporter.ID, im.ref.Export, im.export.Kind, writeOrg); err != nil {
			return nil, err
		}
		allowed, err := importAllowed(ctx, tx, im.exporter, im.export, m.Slug, in.WorkspaceID, wsSlug)
		if err != nil {
			return nil, err
		}
		if !allowed {
			// Request access; auto-approve when the publisher may approve for the exporter.
			canApprove := s.canApproveFor(ctx, tx, im.exporter, in.ActorID)
			status, decided := "pending", any(nil)
			if canApprove {
				status, decided = "approved", nullable(in.ActorID)
			}
			if _, err := tx.Exec(ctx, `insert into flutics.data_grants(org_id, exporter_app_id, export_name, target_type, target_slug, status, source, requested_by, decided_by, decided_at)
				values ($1,$2,$3,'app',$4,$5,'request',$6,$7, case when $5 = 'approved' then now() end)
				on conflict (exporter_app_id, export_name, target_type, target_slug) do update set
				  status = case when flutics.data_grants.status = 'revoked' and $5 = 'pending' then 'pending' when $5 = 'approved' then 'approved' else flutics.data_grants.status end,
				  requested_by = excluded.requested_by, requested_at = now(),
				  decided_by = coalesce(excluded.decided_by, flutics.data_grants.decided_by),
				  decided_at = case when $5 = 'approved' then now() else flutics.data_grants.decided_at end`,
				writeOrg, im.exporter.ID, im.ref.Export, m.Slug, status, nullable(in.ActorID), decided); err != nil {
				return nil, err
			}
		}
	}
	for _, o := range oldImports { // an import this version dropped must not stay readable
		if !slices.ContainsFunc(imports, func(im resolved) bool { return im.exporter.ID == o.ExporterID && im.ref.Export == o.Export }) {
			if err := syncExporterPrivileges(ctx, tx, o.ExporterID); err != nil {
				return nil, err
			}
		}
	}
	if err := syncImporterPrivileges(ctx, tx, appID); err != nil {
		return nil, err
	}
	if len(postImport) > 0 {
		if err := setImportSearchPath(ctx, tx, schema, exportImporterIDs); err != nil {
			return nil, err
		}
	}
	for _, st := range postImport {
		if err := execPlanStep(ctx, tx, st, n); err != nil {
			return res, &Error{Status: 422, Msg: fmt.Sprintf("migration step %s %s failed: %v", st.Op, st.Target, pgMessage(err)), Detail: res}
		}
	}
	for _, id := range exportImporterIDs {
		if err := syncExporterPrivileges(ctx, tx, id); err != nil {
			return nil, err
		}
	}
	if err := checkDependentsSurvive(ctx, tx, n, deps); err != nil {
		return res, err
	}
	if err := typecheckQueries(ctx, tx, schema, vr.Compiled); err != nil {
		return res, err
	}
	if err := s.validatePublishAppEvents(ctx, tx, in.WorkspaceID, appID, m); err != nil {
		return res, err
	}
	if err := s.syncEventTypes(ctx, tx, writeOrg, in.WorkspaceID, appID, m); err != nil {
		return nil, err
	}
	if err := syncExporterPrivileges(ctx, tx, appID); err != nil {
		return nil, err
	}
	if err := checkOwnerScope(ctx, tx, n); err != nil {
		return res, err
	}
	afterCommit, err := s.emitTx(ctx, tx, in.WorkspaceID, appID, m.Slug, "app.published", s.actorFor(ctx, in.ActorID), map[string]any{"app": m.Slug, "name": m.Name, "version": version,
		"trigger": orDefault(in.Trigger, "api"), "created": !exists, "git_sha": in.GitSHA})
	if err != nil {
		return nil, err
	}
	// Write after the version row insert (which rejects duplicate versions)
	// and just before commit so a failed publish cannot replace a committed bundle.
	if storeBundle {
		if err := s.Store.Put(ctx, *bundleKey, in.Bundle, "text/javascript"); err != nil {
			return nil, errf(422, "store bundle: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		if storeBundle {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			if derr := s.Store.Delete(cleanupCtx, *bundleKey); derr != nil {
				slog.WarnContext(cleanupCtx, "delete unpublished bundle failed", "key", *bundleKey, "err", derr)
			}
			cancel()
		}
		return nil, err
	}
	afterCommit()
	cluster.Notify(ctx, s.DB, cluster.ChanApps, in.WorkspaceID) // agent tool lists change
	res.Applied = true
	res.Created = !exists
	pubMeta := map[string]any{
		"version": version, "from_version": fromVersion, "to_version": version,
		"trigger": in.Trigger, "destructive": plan.Destructive, "forced": in.Force,
	}
	maps.Copy(pubMeta, rawSQLMeta)
	for _, w := range vr.Warnings {
		pubMeta["warnings"] = append(asStrings(pubMeta["warnings"]), w.String())
	}
	s.Audit(ctx, in.WorkspaceID, in.ActorID, "", "app.publish", m.Slug, pubMeta)
	app, err := s.appBySlugInWorkspace(ctx, WorkspaceID(in.WorkspaceID), AppSlug(m.Slug))
	if err != nil {
		return nil, err
	}
	s.fillSharing(ctx, app)
	app.CanManage = canManageApp(app, in.ActorID, in.Perms)
	res.App = app
	res.Imports = app.Imports
	return res, nil
}

// canManageApp mirrors the shell's manage bit: workspace admins can manage any
// app; builders only the apps they created.
func canManageApp(a *AppInfo, actorID string, perms rbac.Set) bool {
	if perms.Has(rbac.WorkspacesUpdate) {
		return true
	}
	return a.CreatedBy != nil && actorID != "" && *a.CreatedBy == actorID && perms.Has(rbac.AppsUpdate)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (s *Service) liveManifest(ctx context.Context, versionID string) (*manifest.Manifest, error) {
	if rt, ok := s.rtCache.Load(versionID); ok {
		return rt.(*appRuntime).M, nil
	}
	var mj []byte
	if err := s.DB.QueryRow(ctx, `select manifest from flutics.app_versions where id = $1`, versionID).Scan(&mj); err != nil {
		return nil, err
	}
	return manifest.FromJSON(mj)
}

// DeleteApp drops an app, its schemas and runtime role.
func (s *Service) DeleteApp(ctx context.Context, appID string) error {
	return s.deleteApp(ctx, appID, true)
}

func (s *Service) deleteApp(ctx context.Context, appID string, checkDependents bool) error {
	return retryCatalogConflict(ctx, func(bool) error { return s.deleteAppOnce(ctx, appID, checkDependents) })
}

func (s *Service) deleteAppOnce(ctx context.Context, appID string, checkDependents bool) error {
	var schema, wsID, slug string
	if err := s.DB.QueryRow(ctx, `select schema_name, workspace_id, slug from flutics.apps where id = $1`, appID).Scan(&schema, &wsID, &slug); err != nil {
		if noRows(err) {
			return ErrNotFound
		}
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "app_publish:"+wsID+"/"+slug); err != nil {
		return err
	}
	// FOR UPDATE conflicts with the key-share lock an importer's publish holds
	// while inserting app_imports, so the check below cannot miss it.
	if _, err := tx.Exec(ctx, `select 1 from flutics.apps where id = $1 for update`, appID); err != nil {
		return err
	}
	depQ := `select distinct a.slug from flutics.app_imports i
		join flutics.apps a on a.id = i.importer_app_id
		where i.exporter_app_id = $1 and i.importer_app_id <> $1`
	depArgs := []any{appID}
	if !checkDependents {
		depQ += ` and a.workspace_id <> $2`
		depArgs = append(depArgs, wsID)
	}
	depQ += ` order by a.slug`
	rows, err := tx.Query(ctx, depQ, depArgs...)
	if err != nil {
		return err
	}
	importers := []string{}
	for rows.Next() {
		var sslug string
		if err := rows.Scan(&sslug); err != nil {
			rows.Close()
			return err
		}
		importers = append(importers, sslug)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(importers) > 0 {
		return errf(409, "app is imported by: %s", strings.Join(importers, ", "))
	}
	if _, err := tx.Exec(ctx, `update flutics.event_outbox set processed_at = now(), processed_by = 'app.delete'
		where processed_at is null and event->>'app_id' = $1`, appID); err != nil {
		return err
	}
	n := names(appID, "", schema)
	rows, err = tx.Query(ctx, `select 'exports_' || a.schema_name, i.export_name from flutics.app_imports i
		join flutics.apps a on a.id = i.exporter_app_id where i.importer_app_id = $1 and i.kind = 'view'`, appID)
	if err != nil {
		return err
	}
	type exportGrant struct{ xs, ex string }
	revoke := []exportGrant{}
	for rows.Next() {
		var g exportGrant
		if err := rows.Scan(&g.xs, &g.ex); err != nil {
			rows.Close()
			return err
		}
		revoke = append(revoke, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Owner is missing on apps not republished since it was introduced.
	rows, err = tx.Query(ctx, `select rolname from pg_roles where rolname = any($1)`, []string{n.Role, n.Owner})
	if err != nil {
		return err
	}
	roles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, role := range roles {
		R := manifest.QuoteIdent(role)
		for _, g := range revoke { // only the exporter role, which owns the view, can revoke this
			if err := withExporterRole(ctx, tx, strings.TrimPrefix(g.xs, "exports_"), func() error {
				_, err := tx.Exec(ctx, fmt.Sprintf("revoke all on %s.%s from %s", manifest.QuoteIdent(g.xs), manifest.QuoteIdent(g.ex), R))
				return err
			}); err != nil {
				return err
			}
		}
	}
	for _, sql := range []string{
		"drop schema if exists " + manifest.QuoteIdent(n.ExportSchema) + " cascade",
		"drop schema if exists " + manifest.QuoteIdent(n.Schema) + " cascade",
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	for _, role := range roles {
		R := manifest.QuoteIdent(role)
		for _, sql := range []string{manifest.GrantInherit(role), "drop owned by " + R + " cascade", "drop role " + R} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `delete from flutics.data_grants where target_type = 'app' and target_slug = (select slug from flutics.apps where id = $1)`, appID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.apps where id = $1`, appID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanApps, wsID)
	return nil
}

func (s *Service) auditPublishFailure(ctx context.Context, wsID, actorID, slug, fromVer, toVer string, e *Error, extra map[string]any) {
	msg := e.Msg
	if len(msg) > 300 {
		msg = msg[:300]
	}
	meta := map[string]any{
		"from_version": fromVer,
		"to_version":   toVer,
		"error":        msg,
	}
	maps.Copy(meta, extra)
	s.recordAudit(ctx, wsID, actorID, "", "app.publish", slug, "error", e.Status, meta)
}

func semverParts(v string) [3]int {
	var p [3]int
	for i, s := range strings.SplitN(v, ".", 3) {
		p[i], _ = strconv.Atoi(s)
	}
	return p
}

func semverLess(a, b string) bool {
	pa, pb := semverParts(a), semverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func bumpPatch(v string) string {
	if v == "" {
		return "0.1.0"
	}
	p := semverParts(v)
	return fmt.Sprintf("%d.%d.%d", p[0], p[1], p[2]+1)
}

func setImportSearchPath(ctx context.Context, tx pgx.Tx, schema string, exporterAppIDs []string) error {
	sp := []string{manifest.QuoteIdent(schema)}
	seen := map[string]bool{}
	for _, id := range exporterAppIDs {
		var exSchema string
		if err := tx.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, id).Scan(&exSchema); err != nil {
			return err
		}
		xs := manifest.QuoteIdent("exports_" + exSchema)
		if seen[xs] {
			continue
		}
		seen[xs] = true
		sp = append(sp, xs)
	}
	sp = append(sp, "flutics_rt", "pg_catalog")
	_, err := tx.Exec(ctx, fmt.Sprintf("set local search_path = %s", strings.Join(sp, ", ")))
	return err
}

// typecheckQueries prepares every query against the migrated schema so type and
// name errors surface at publish time instead of at the first call.
func typecheckQueries(ctx context.Context, tx pgx.Tx, schema string, c *manifest.Compiled) error {
	if c == nil {
		return nil
	}
	path := []string{manifest.QuoteIdent(schema)}
	rows, err := tx.Query(ctx, `select distinct 'exports_' || a.schema_name from flutics.app_imports i join flutics.apps a on a.id = i.exporter_app_id
		where i.importer_app_id = (select id from flutics.apps where schema_name = $1) and i.kind = 'view'`, schema)
	if err != nil {
		return err
	}
	for rows.Next() {
		var sn string
		rows.Scan(&sn)
		path = append(path, manifest.QuoteIdent(sn))
	}
	rows.Close()
	path = append(path, "flutics_rt", "pg_catalog")
	if _, err := tx.Exec(ctx, "set local search_path = "+strings.Join(path, ", ")); err != nil {
		return err
	}
	ids := make([]string, 0, len(c.Queries))
	for id := range c.Queries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if c.Queries[id].Query.Connection != "" {
			continue // runs on an external connection, not in Postgres
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		_, err = sp.Prepare(ctx, "", c.Queries[id].SQL)
		sp.Rollback(ctx)
		if err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && (pe.Code == "42P01" || pe.Code == "42501" || pe.Code == "3F000") {
				continue // pending imports and privileges are checked at runtime
			}
			return &Error{Status: 422, Msg: fmt.Sprintf("query %s: %s", id, pgMessage(err))}
		}
	}
	// The selects of cache writes, publishes and channel checks.
	type live struct{ what, sql string }
	var selects []live
	for id, cws := range c.Caches {
		for _, cw := range cws {
			selects = append(selects, live{fmt.Sprintf("action %s: cache %s", id, cw.Namespace), "select e.key::text, to_jsonb(e.value) from (" + cw.SQL + "\n) e"})
		}
	}
	for id, ps := range c.Publishes {
		for _, p := range ps {
			selects = append(selects, live{fmt.Sprintf("action %s: publish %s", id, p.Channel), "select e.key::text, to_jsonb(e.data) from (" + p.SQL + "\n) e"})
		}
	}
	for channel, a := range c.Authorize {
		selects = append(selects, live{"channel " + channel + ": authorize", "select exists(select 1 from (" + a.SQL + "\n) a)"})
	}
	slices.SortStableFunc(selects, func(a, b live) int { return strings.Compare(a.what, b.what) })
	for _, l := range selects {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		_, err = sp.Prepare(ctx, "", l.sql)
		sp.Rollback(ctx)
		if err != nil {
			var pe *pgconn.PgError
			if errors.As(err, &pe) && (pe.Code == "42P01" || pe.Code == "42501" || pe.Code == "3F000") {
				continue
			}
			return &Error{Status: 422, Msg: fmt.Sprintf("%s: %s", l.what, pgMessage(err))}
		}
	}
	actionIDs := make([]string, 0, len(c.Emits))
	for id := range c.Emits {
		actionIDs = append(actionIDs, id)
	}
	sort.Strings(actionIDs)
	for _, id := range actionIDs {
		for _, ce := range c.Emits[id] {
			what := fmt.Sprintf("action %s: emit %s", id, ce.Emit.Type)
			if err := typecheckEmitSQL(ctx, tx, ce.SQL); err != nil {
				var pe *pgconn.PgError
				if errors.As(err, &pe) && (pe.Code == "42P01" || pe.Code == "42501" || pe.Code == "3F000") {
					continue
				}
				return &Error{Status: 422, Msg: fmt.Sprintf("%s: %s", what, pgMessage(err))}
			}
		}
	}
	return nil
}

// emitTypecheckSQL prepares each emit: data (jsonb) is required; subject,
// correlation_id and dedupe_key are type-checked when present.
func emitTypecheckSQL(inner string) string {
	return "select e.data::jsonb from (" + inner + "\n) e limit 0"
}

func typecheckEmitSQL(ctx context.Context, tx pgx.Tx, inner string) error {
	stmts := []struct {
		required bool
		sql      string
	}{
		{true, emitTypecheckSQL(inner)},
		{false, "select e.subject::text from (" + inner + "\n) e limit 0"},
		{false, "select e.correlation_id::text from (" + inner + "\n) e limit 0"},
		{false, "select e.dedupe_key::text from (" + inner + "\n) e limit 0"},
	}
	for _, s := range stmts {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		_, err = sp.Prepare(ctx, "", s.sql)
		sp.Rollback(ctx)
		if err == nil {
			continue
		}
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "42703" && !s.required {
			continue
		}
		return err
	}
	return nil
}

func planStepUsesMigratorRole(op string) bool {
	switch op {
	case "setup", "release_export_view", "drop_export_view", "create_export_view", "replace_export_view", "ensure_export_view", "repair_export_view":
		return true
	}
	return false
}

func execAsOwner(ctx context.Context, tx pgx.Tx, n manifest.Names, fn func() error) error {
	n.EnsureOwner()
	if _, err := tx.Exec(ctx, "set local role "+manifest.QuoteIdent(n.Owner)); err != nil {
		return err
	}
	err := fn()
	if _, rr := tx.Exec(ctx, "reset role"); rr != nil && err == nil {
		err = rr
	}
	return err
}

func execPlanStep(ctx context.Context, tx pgx.Tx, st manifest.Step, n manifest.Names) error {
	switch st.Op {
	case "migrate_data", "post_import_hooks":
		return execMigrationBypassRLS(ctx, tx, n, st.SQL)
	case "rename_table": // carries the table's own migrate statements
		ddl, dml := splitMigrationDDL(st.SQL)
		return execMigrationBypassRLS(ctx, tx, n, append(ddl, dml...))
	}
	if st.Op == "ensure_export_view" {
		// A hook may have cascaded the view away; otherwise leave it alone.
		var found bool
		view := manifest.QuoteIdent(n.ExportSchema) + "." + manifest.QuoteIdent(st.Target)
		if err := tx.QueryRow(ctx, `select to_regclass($1) is not null`, view).Scan(&found); err != nil || found {
			return err
		}
	}
	if planStepUsesMigratorRole(st.Op) {
		return execAsMigrator(ctx, tx, st, n)
	}
	return execAsOwner(ctx, tx, n, func() error { return execAsMigrator(ctx, tx, st, n) })
}

// execAsMigrator runs a step's platform-generated SQL as the current role.
func execAsMigrator(ctx context.Context, tx pgx.Tx, st manifest.Step, _ manifest.Names) error {
	for _, sql := range st.SQL {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}

func splitMigrationDDL(sqls []string) (ddl, dml []string) {
	for _, sql := range sqls {
		if migrationDML(sql) {
			dml = append(dml, sql)
		} else {
			ddl = append(ddl, sql)
		}
	}
	return ddl, dml
}

func migrationDML(sql string) bool {
	s := strings.TrimSpace(strings.ToLower(sql))
	return strings.HasPrefix(s, "update ") || strings.HasPrefix(s, "insert ") ||
		strings.HasPrefix(s, "delete ") || strings.HasPrefix(s, "with ")
}

// execMigrationBypassRLS runs app-written SQL as the app's owner role, which
// also bypasses the policies: app tables do not force RLS. SET ROLE alone would
// not contain it, because the SQL could RESET ROLE; inside a SECURITY DEFINER
// function Postgres refuses that. Deferred triggers fire inside it too.
func execMigrationBypassRLS(ctx context.Context, tx pgx.Tx, n manifest.Names, sqls []string) error {
	if len(sqls) == 0 {
		return nil
	}
	fn := manifest.QuoteIdent(n.Schema) + ".flutics_apply(sql text)"
	var searchPath, orgID string
	if err := tx.QueryRow(ctx, `select current_setting('search_path'), coalesce(current_setting('flutics.org_id', true), '')`).Scan(&searchPath, &orgID); err != nil {
		return err
	}
	for _, sql := range sqls {
		// The owner role owns the function, so SQL may redefine it: create it anew for each statement.
		if err := execAsOwner(ctx, tx, n, func() error {
			_, err := tx.Exec(ctx, fmt.Sprintf(`create or replace function %s returns void language plpgsql security definer as
				$fn$ begin execute sql; set constraints all immediate; end $fn$; revoke all on function %s from public`, fn, fn))
			return err
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "select "+manifest.QuoteIdent(n.Schema)+".flutics_apply($1::text)", sql); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `select pg_catalog.set_config('search_path', $1, true), pg_catalog.set_config('flutics.org_id', $2, true)`, searchPath, orgID); err != nil {
			return err
		}
	}
	return execAsOwner(ctx, tx, n, func() error {
		_, err := tx.Exec(ctx, "drop function if exists "+fn)
		return err
	})
}

func checkOwnerScope(ctx context.Context, tx pgx.Tx, n manifest.Names) error {
	n.EnsureOwner()
	var desc string
	err := tx.QueryRow(ctx, `
select pg_describe_object(d.classid, d.objid, 0)
from pg_shdepend d
join pg_roles r on r.oid = d.refobjid
where d.dbid = (select oid from pg_database where datname = current_database())
  and d.deptype = 'o'
  and r.rolname = $1
  and not (
    (d.classid = 'pg_namespace'::regclass::oid and d.objid = (select oid from pg_namespace where nspname = $2))
    or exists (select 1 from pg_class c join pg_namespace ns on ns.oid = c.relnamespace
      where c.oid = d.objid and d.classid = 'pg_class'::regclass::oid and ns.nspname = $2)
    or exists (select 1 from pg_proc p2 join pg_namespace ns on ns.oid = p2.pronamespace
      where p2.oid = d.objid and d.classid = 'pg_proc'::regclass::oid and ns.nspname = $2)
    or exists (select 1 from pg_type t join pg_namespace ns on ns.oid = t.typnamespace
      where t.oid = d.objid and d.classid = 'pg_type'::regclass::oid and ns.nspname = $2)
  )
limit 1`, n.Owner, n.Schema).Scan(&desc)
	if noRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return &Error{Status: 422, Msg: fmt.Sprintf("app owner role must not own objects outside %s (found %s)", n.Schema, desc)}
}

func mustPGType(t string) string { p, _ := manifest.PGType(t); return p }

func exportColumnNames(e *manifest.Export) string {
	names := make([]string, len(e.Columns))
	for i, c := range e.Columns {
		names[i] = c.Name
	}
	return strings.Join(names, ", ")
}
