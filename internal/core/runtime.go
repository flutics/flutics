package core

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/tracing"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type appRuntime struct {
	AppID, OrgID, WorkspaceID, WorkspaceSlug, Slug, Name, Schema, Role, VersionID, Version string
	M                                                                                      *manifest.Manifest
	C                                                                                      *manifest.Compiled
	ImportSchemas                                                                          []string
	Owner                                                                                  string // role that owns the app's tables
	columns                                                                                columnCache
	loadedAt                                                                               time.Time
}

// An app in use reloads every 30 s, so an older entry is a replaced version or an idle app.
const rtCacheTTL = 10 * time.Minute

// Result of a query or action.
type Result struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	RowCount  int              `json:"row_count"`
	Truncated bool             `json:"truncated,omitempty"`
	Reason    string           `json:"reason,omitempty"` // rows | bytes when truncated
	Ms        float64          `json:"ms"`
	Status    int              `json:"status,omitempty"`
	Replayed  bool             `json:"replayed,omitempty"`
	// NextCursor continues a paged agent query. It is opaque and signed.
	NextCursor string `json:"next_cursor,omitempty"`
	// HasMore reports that another page exists (internal; exposed as NextCursor).
	HasMore bool `json:"-"`
	// Paged reports that the query was wrapped for agent paging. Unordered
	// queries are never paged, so they return one truncated page.
	Paged bool `json:"-"`
	// Metric carries what a metrics.* call returns beyond rows: the metric
	// list, lineage, and for explain the generated SQL.
	Metric map[string]any `json:"metric,omitempty"`
}

// AppRef is minimal app identity used by HTTP handlers.
type AppRef struct {
	ID, WorkspaceID, Slug, Name, Kind, Version, Toolchain, BundleKey, ContentPath string
	CreatedBy                                                                     *string
}

// FindApp resolves an app by id (current version). Slugs require FindAppInWorkspace.
func (s *Service) FindApp(ctx context.Context, appID string) (*AppRef, error) {
	if !uuidLike(appID) {
		return nil, errf(400, "app lookup requires app id; use workspace-scoped lookup for slug")
	}
	return s.scanAppRef(ctx, `a.id = $1`, appID)
}

// FindAppInWorkspace resolves an app by id or slug within one workspace.
func (s *Service) FindAppInWorkspace(ctx context.Context, workspaceID WorkspaceID, idOrSlug string) (*AppRef, error) {
	if uuidLike(idOrSlug) {
		return s.scanAppRef(ctx, `a.workspace_id = $1 and a.id = $2`, string(workspaceID), idOrSlug)
	}
	return s.scanAppRef(ctx, `a.workspace_id = $1 and a.slug = $2`, string(workspaceID), idOrSlug)
}

func (s *Service) scanAppRef(ctx context.Context, where string, args ...any) (*AppRef, error) {
	r := &AppRef{}
	var bk *string
	err := s.DB.QueryRow(ctx, `select a.id, a.workspace_id, a.slug, a.name, a.kind, v.version, v.toolchain, v.bundle_key, a.content_path, a.created_by
		from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		join flutics.workspaces w on w.id = a.workspace_id
		where `+where, args...).
		Scan(&r.ID, &r.WorkspaceID, &r.Slug, &r.Name, &r.Kind, &r.Version, &r.Toolchain, &bk, &r.ContentPath, &r.CreatedBy)
	if noRows(err) {
		return nil, ErrNotFound
	}
	if bk != nil {
		r.BundleKey = *bk
	}
	return r, err
}

// FindAppOnContentOrigin resolves an app for /w/{workspace}/apps/{slug} on the content origin.
func (s *Service) FindAppOnContentOrigin(ctx context.Context, wsSlug, appSlug string) (*AppRef, error) {
	if wsSlug == "" {
		return nil, ErrNotFound
	}
	return s.scanAppRef(ctx, `w.slug = $1 and a.slug = $2`, wsSlug, appSlug)
}

func (s *Service) runtimeFor(ctx context.Context, appID string) (*appRuntime, error) {
	rt := &appRuntime{}
	var mj []byte
	err := s.DB.QueryRow(ctx, `select a.id, a.org_id, a.workspace_id, w.slug, a.slug, a.name, a.schema_name, v.id, v.version, v.manifest from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id
		join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, appID).
		Scan(&rt.AppID, &rt.OrgID, &rt.WorkspaceID, &rt.WorkspaceSlug, &rt.Slug, &rt.Name, &rt.Schema, &rt.VersionID, &rt.Version, &mj)
	if noRows(err) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if c, ok := s.rtCache.Load(rt.VersionID); ok {
		cached := c.(*appRuntime)
		if time.Since(cached.loadedAt) < 30*time.Second {
			return cached, nil
		}
	}
	rt.Role = rt.Schema + "_rt"
	if rt.M, err = manifest.FromJSON(mj); err != nil {
		return nil, err
	}
	vr := manifest.ValidateStored(rt.M)
	if !vr.OK() {
		return nil, errf(409, "app %s must be corrected and published again: %s", rt.Slug, vr.Error())
	}
	rt.C = vr.Compiled
	exporters, err := s.viewExporters(ctx, appID)
	if err != nil {
		return nil, err
	}
	for _, e := range exporters {
		if err := s.checkExporter(e); err != nil { // an imported view runs its exporter's SQL
			return nil, err
		}
		rt.ImportSchemas = append(rt.ImportSchemas, "exports_"+e.schema)
	}
	rt.Owner = names("", "", rt.Schema).Owner
	for _, schema := range append([]string{rt.Schema}, rt.ImportSchemas...) { // an imported view runs its exporter's functions
		if err := s.ensureContained(ctx, strings.TrimPrefix(schema, "exports_")); err != nil {
			return nil, err
		}
	}
	rt.loadedAt = time.Now()
	s.rtCache.Store(rt.VersionID, rt)
	s.evictStaleRuntimes()
	return rt, nil
}

type viewExporter struct {
	schema, slug string
	versionID    *string
	manifest     []byte
}

func (s *Service) viewExporters(ctx context.Context, importerID string) ([]viewExporter, error) {
	rows, err := s.DB.Query(ctx, `select a.schema_name, a.slug, v.id, v.manifest from flutics.apps a
		left join flutics.app_versions v on v.id = a.current_version_id
		where a.id in (select exporter_app_id from flutics.app_imports where importer_app_id = $1 and kind = 'view')
		order by a.schema_name`, importerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e viewExporter, err error) {
		err = row.Scan(&e.schema, &e.slug, &e.versionID, &e.manifest)
		return e, err
	})
}

func (s *Service) checkExporter(e viewExporter) error {
	if e.versionID == nil {
		return nil
	}
	if c, ok := s.rtCache.Load(*e.versionID); ok && time.Since(c.(*appRuntime).loadedAt) < 30*time.Second {
		return nil // checked when it was loaded
	}
	m, err := manifest.FromJSON(e.manifest)
	if err != nil {
		return err
	}
	if vr := manifest.ValidateStored(m); !vr.OK() {
		return errf(409, "imported app %s must be corrected and published again: %s", e.slug, vr.Error())
	}
	return nil
}

func (s *Service) evictStaleRuntimes() {
	cutoff := time.Now().Add(-rtCacheTTL)
	s.rtCache.Range(func(k, v any) bool {
		if v.(*appRuntime).loadedAt.Before(cutoff) {
			s.rtCache.Delete(k)
		}
		return true
	})
}

func (s *Service) beginSession(ctx context.Context, rt *appRuntime, id *Identity, readOnly bool, statementTimeout time.Duration) (pgx.Tx, error) {
	opts := pgx.TxOptions{}
	if readOnly {
		opts.AccessMode = pgx.ReadOnly
	}
	release, err := s.appLim.acquire(ctx, rt.AppID)
	if err != nil {
		return nil, err
	}
	raw, err := s.DB.BeginTx(ctx, opts)
	if err != nil {
		release()
		return nil, err
	}
	raw = &pooledTx{Tx: raw, release: release}
	groups, _ := json.Marshal(lowerAll(id.Groups))
	path := []string{manifest.QuoteIdent(rt.Schema)}
	for _, x := range rt.ImportSchemas {
		path = append(path, manifest.QuoteIdent(x))
	}
	path = append(path, "flutics_rt")
	if statementTimeout <= 0 {
		statementTimeout = s.Cfg.DefaultActionTimeout
	}
	kind := id.Kind
	if kind == "" {
		kind = "internal"
	}
	linkHash := ""
	if id.LinkToken != "" {
		linkHash = hex.EncodeToString(auth.HashToken(id.LinkToken))
	}
	orgID := org.FromContextOrDefault(ctx, s.Cfg.Cell.Mode)
	if orgID == (org.ID{}) {
		orgID = org.DefaultID
	}
	tx, err := newAppTx(ctx, raw, rt.Role, strings.Join(path, ", "), [][2]string{
		{"flutics.user_id", id.UserID}, {"flutics.user_email", id.Email}, {"flutics.groups", string(groups)},
		{"flutics.user_kind", kind}, {"flutics.link_token_hash", linkHash}, {"flutics.org_id", orgID.String()},
		{"statement_timeout", statementTimeout.String()}, {"lock_timeout", s.Cfg.LockTimeout.String()},
		{"idle_in_transaction_session_timeout", s.Cfg.MaxActionTimeout.String()},
	})
	if err != nil {
		raw.Rollback(ctx)
		return nil, err
	}
	tx.readOnly, tx.columns = readOnly, &rt.columns
	return tx, nil
}

func lowerAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strings.ToLower(x)
	}
	return out
}

func (s *Service) rateLimit(ctx context.Context, key, spec string) error {
	n, per, err := manifest.ParseRate(spec)
	if err != nil || n == 0 {
		return nil
	}
	if !s.Limiter.Allow(ctx, key, n, time.Duration(per)*time.Second) {
		e := codedErr(429, "rate_limited", "rate limit exceeded (%s); retry after %s", spec, time.Duration(per)*time.Second)
		e.RetryAfter = per
		return e
	}
	return nil
}

// RunQuery executes a declared query as the caller. Client SQL is never accepted.
func (s *Service) RunQuery(ctx context.Context, appID, queryID string, args map[string]any, id *Identity) (*Result, error) {
	return s.RunQueryPage(ctx, appID, queryID, args, id, nil)
}

// RunQueryPage is RunQuery with optional agent paging. The stored SQL is
// wrapped server-side; clients still cannot supply SQL.
func (s *Service) RunQueryPage(ctx context.Context, appID, queryID string, args map[string]any, id *Identity, opts *AgentQueryOptions) (res *Result, err error) {
	start := time.Now()
	if op, ok := strings.CutPrefix(queryID, metricsPrefix); ok {
		return s.runMetrics(ctx, appID, op, args, id)
	}
	defer func() { metrics.ObserveQuery(appID, queryID, start, err) }()
	// Annotate the active span so a trace identifies the app and query without
	// adding a per-query span layer; arguments stay out of it.
	if span := trace.SpanFromContext(ctx); span.SpanContext().IsValid() {
		span.SetAttributes(attribute.String("flutics.app_id", appID), attribute.String("flutics.query_id", queryID))
	}
	// The child db.query span is started by the pgx tracer, which inherits
	// nothing from its parent; hand it the identifiers through the context.
	ctx = tracing.WithQuerySpanAttrs(ctx, appID, queryID)
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	cq := rt.C.Queries[queryID]
	if cq == nil {
		return nil, errf(404, "query %q is not declared in %s's manifest", queryID, rt.Slug)
	}
	aud, err := s.audienceForApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	if err := s.CheckRuntimeAccess(ctx, appID, id.UserID, rt.M, aud, id, queryID, ""); err != nil {
		return nil, err
	}
	if err := checkQueryRequire(cq, id); err != nil {
		return nil, err
	}
	rlKey := "q:" + runtimeRateKey(ctx, id, appID, queryID)
	if err := s.rateLimit(ctx, rlKey, cq.Query.RateLimit); err != nil {
		return nil, err
	}
	if err := s.enforceQueryQuota(ctx, rt, id.UserID); err != nil {
		return nil, err
	}
	for k := range args {
		if a := cq.Args[k]; a == nil || a.Source == "session" {
			return nil, errf(400, "unknown argument %q", k)
		}
	}
	params := make([]any, len(cq.Params))
	for i, name := range cq.Params {
		a := cq.Args[name]
		if a.Source == "session" || a.Type == "" {
			switch name {
			case "user_id":
				params[i] = id.UserID
			case "user_email":
				params[i] = id.Email
			}
			continue
		}
		v, err := a.Coerce(args[name])
		if err != nil {
			return nil, &Error{Status: 400, Msg: err.Error()}
		}
		if v == nil {
			params[i] = nil
		} else {
			params[i] = *v
		}
	}
	if cq.Query.Connection != "" {
		return s.runSnowflakeQuery(ctx, rt, cq, params, id, start)
	}
	pageSize := 0
	// LIMIT/OFFSET alone cannot promise stable pages, so only ordered queries
	// are paged. An unordered query returns one bounds-limited page with
	// truncated: true and no cursor instead of silently repeating/skipping rows.
	if opts != nil && opts.PageSize > 0 && !hasLimitArg(cq.Args) && manifest.HasOrderBy(cq.SQL) {
		pageSize = opts.PageSize
		if l := cq.Query.Limits; l != nil && l.MaxRows > 0 && l.MaxRows < pageSize {
			pageSize = l.MaxRows
		}
	}
	maxRows, maxBytes, timeoutDur := s.effectiveQueryLimits(ctx, rt.WorkspaceID, cq.Query.Limits)
	if pageSize > 0 {
		maxRows = pageSize + 1
	}
	timeout := timeoutDur.String()
	tx, err := s.beginSession(ctx, rt, id, true, timeoutDur)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	sql := cq.SQL
	if pageSize > 0 {
		var extra []int
		sql, extra = agentPageSQL(cq.SQL, len(params), pageSize, opts.Offset)
		params = append(params, extra[0], extra[1])
	}
	rows, err := tx.Query(ctx, sql, params...)
	if err != nil {
		if pgTimeout(err) {
			return nil, codedErr(408, "query_timeout", "query exceeded statement timeout (%s)", timeout)
		}
		return nil, s.importErr(ctx, rt, err)
	}
	res, err = collect(rows, maxRows, maxBytes, false)
	if err != nil {
		if pgTimeout(err) {
			return nil, codedErr(408, "query_timeout", "query exceeded statement timeout (%s)", timeout)
		}
		return nil, s.importErr(ctx, rt, err)
	}
	if pageSize > 0 {
		res.Paged = true
		if len(res.Rows) > pageSize && res.Reason != "bytes" {
			res.Rows = res.Rows[:pageSize]
			res.RowCount = pageSize
			res.HasMore = true
			res.NextCursor = s.AgentCursor(appID, queryID, args, opts.Offset+pageSize)
			// A full page plus a cursor is not a truncated result.
			res.Truncated = false
			res.Reason = ""
		} else if res.Truncated && res.Reason == "bytes" && len(res.Rows) > 0 {
			// The byte budget stopped the page early. The returned rows are a
			// prefix of the result, so continue right after them.
			res.HasMore = true
			res.NextCursor = s.AgentCursor(appID, queryID, args, opts.Offset+len(res.Rows))
		}
	}
	res.Ms = float64(time.Since(start).Microseconds()) / 1000
	s.Usage.Add("queries", 1)
	auditMeta := map[string]any{"rows": res.RowCount, "truncated": res.Truncated, "ms": res.Ms}
	if res.Reason != "" {
		auditMeta["reason"] = res.Reason
	}
	s.Audit(ctx, rt.WorkspaceID, id.UserID, "", "query.run", rt.Slug+"."+queryID, auditMeta)
	return res, nil
}

func pgTimeout(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "57014"
}

func collect(rows pgx.Rows, maxRows int, maxBytes int, strict bool) (*Result, error) {
	defer rows.Close()
	fds := rows.FieldDescriptions()
	res := &Result{Columns: make([]string, len(fds)), Rows: []map[string]any{}}
	for i, f := range fds {
		res.Columns[i] = f.Name
	}
	var bytesUsed int
	for rows.Next() {
		if len(res.Rows) >= maxRows {
			if strict {
				return nil, codedErr(413, "result_too_large", "result exceeds the configured size limit")
			}
			res.Truncated = true
			res.Reason = "rows"
			break
		}
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := make(map[string]any, len(vals))
		for i, v := range vals {
			row[res.Columns[i]] = jsonValue(v, fds[i].DataTypeOID)
		}
		rowBytes := 0
		if maxBytes > 0 {
			encoded, err := json.Marshal(row)
			if err != nil {
				return nil, err
			}
			rowBytes = len(encoded)
			if rowBytes > maxBytes {
				if strict {
					return nil, codedErr(413, "result_too_large", "result exceeds the configured size limit")
				}
				res.Truncated = true
				res.Reason = "bytes"
				break
			}
			if bytesUsed+rowBytes > maxBytes {
				if strict {
					return nil, codedErr(413, "result_too_large", "result exceeds the configured size limit")
				}
				res.Truncated = true
				res.Reason = "bytes"
				break
			}
			bytesUsed += rowBytes
		}
		res.Rows = append(res.Rows, row)
	}
	res.RowCount = len(res.Rows)
	return res, rows.Err()
}

func jsonValue(v any, oid uint32) any {
	switch x := v.(type) {
	case nil:
		return nil
	case [16]byte:
		return fmt.Sprintf("%x-%x-%x-%x-%x", x[0:4], x[4:6], x[6:8], x[8:10], x[10:16])
	case pgtype.Numeric:
		f, err := x.Float64Value()
		if err != nil || !f.Valid {
			return nil
		}
		return f.Float64
	case time.Time:
		if oid == pgtype.DateOID {
			return x.Format("2006-01-02")
		}
		return x.UTC().Format(time.RFC3339)
	case pgtype.Interval, pgtype.Time:
		return fmt.Sprint(x)
	case []byte:
		return string(x)
	}
	return v
}

var rlsTable = regexp.MustCompile(`for table "([^"]+)"`)

func mapPgErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "42501":
			if strings.Contains(pe.Message, "row-level security") {
				table := pe.TableName
				if m := rlsTable.FindStringSubmatch(pe.Message); table == "" && m != nil {
					table = m[1] // Postgres names the table only in the message
				}
				if table == "" {
					return errf(403, "not permitted by row-level security")
				}
				return errf(403, "not permitted by row-level security on %s", table)
			}
			return errf(403, "permission denied: %s", pe.Message)
		case "23505":
			return errf(409, "duplicate value: %s", pe.Detail)
		case "23503":
			return errf(400, "referenced row does not exist")
		case "23514":
			return codedErr(422, "unprocessable_entity", "value violates constraint %s", pe.ConstraintName)
		case "23502":
			return errf(400, "%s is required", pe.ColumnName)
		case "22P02", "22007", "22008", "22003":
			return errf(400, "invalid value: %s", pe.Message)
		case "57014":
			return codedErr(408, "query_timeout", "statement timed out")
		case "55P03":
			return errf(409, "could not acquire row lock within lock_timeout")
		case "25P03":
			return codedErr(408, "query_timeout", "idle-in-transaction timeout exceeded")
		}
		return errf(400, "%s", pe.Message)
	}
	return err
}

// importErr explains failures caused by imports that are not (or no longer) granted.
func (s *Service) importErr(ctx context.Context, rt *appRuntime, err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "42P01" || pe.Code == "42501") {
		for _, ref := range rt.M.ParsedImports() {
			if !strings.Contains(pe.Message, `"`+ref.Export+`"`) && !strings.Contains(pe.Message, " "+ref.Export) {
				continue
			}
			ex, e2 := s.appBySlugInWorkspace(ctx, WorkspaceID(rt.WorkspaceID), AppSlug(ref.App))
			if e2 != nil {
				return errf(403, "imported app %s no longer exists", ref.App)
			}
			e, _, _ := exportOf(ctx, s.DB, ex.ID, ref.Export)
			_, _, st, _ := accessVia(ctx, s.DB, ex.ID, ex.WorkspaceID, e, rt.Slug, rt.WorkspaceID, rt.WorkspaceSlug)
			switch st {
			case "pending":
				return errf(403, "access to %s.%s is awaiting approval by %s", ref.App, ref.Export, ex.Name)
			case "approved":
			default:
				return errf(403, "%s.%s is not shared with %s", ref.App, ref.Export, rt.Name)
			}
		}
	}
	return mapPgErr(err)
}

func pgMessage(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Message
	}
	return err.Error()
}

// RunAction executes a declared action (or an imported, granted action of another app).
func (s *Service) RunAction(ctx context.Context, appID, actionID string, args map[string]any, id *Identity, opts *ActionRunOpts) (res *Result, err error) {
	start := time.Now()
	defer func() { metrics.ObserveAction(appID, actionID, start, err) }()
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	if actionID == metricsPrefix+"cost_run" {
		return s.runCostRun(ctx, appID, args, id)
	}
	if strings.Contains(actionID, ".") {
		return s.runImportedAction(ctx, rt, actionID, args, id, start, opts)
	}
	a := rt.M.Action(actionID)
	if a == nil {
		return nil, errf(404, "action %q is not declared in %s's manifest", actionID, rt.Slug)
	}
	aud, err := s.audienceForApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	if err := s.CheckRuntimeAccess(ctx, appID, id.UserID, rt.M, aud, id, "", actionID); err != nil {
		return nil, err
	}
	if err := checkActionRequire(a, id); err != nil {
		return nil, err
	}
	rlKey := "a:" + runtimeRateKey(ctx, id, appID, actionID)
	if err := s.rateLimit(ctx, rlKey, a.RateLimit); err != nil {
		return nil, err
	}
	if err := s.enforceActionQuota(ctx, rt, id.UserID); err != nil {
		return nil, err
	}
	idemKey := ""
	if opts != nil {
		idemKey = strings.TrimSpace(opts.IdempotencyKey)
	}
	if idemKey != "" {
		var done bool
		res, done, err = s.checkIdempotency(ctx, appID, actionID, idemKey, hashActionArgs(args))
		if done || err != nil {
			if res != nil {
				res.Ms = float64(time.Since(start).Microseconds()) / 1000
			}
			return res, err
		}
	}
	if a.Kind == "transaction" {
		res, err = s.execTransaction(ctx, rt, a, args, id, s.actionEvent(rt, rt, a, id), idemKey)
	} else {
		res, err = s.execAction(ctx, rt, a, args, id, s.actionEvent(rt, rt, a, id), rt.AppID)
	}
	if err != nil {
		return nil, err
	}
	res.Ms = float64(time.Since(start).Microseconds()) / 1000
	return res, nil
}

// emitFn records an event for an action result: inside tx (outbox) for data
// actions, or right away (tx nil) for webhooks. It returns a function to run
// after the commit.
type emitFn func(ctx context.Context, tx pgx.Tx, res *Result) (func(), error)

// actionEvent builds action.executed (logged by the exporter app for imported actions).
func (s *Service) actionEvent(owner, caller *appRuntime, a *manifest.Action, id *Identity) emitFn {
	return func(ctx context.Context, tx pgx.Tx, res *Result) (func(), error) {
		p := map[string]any{"action": a.ID, "kind": a.Kind, "rows": res.RowCount}
		if res.Status != 0 {
			p["status"] = res.Status
		}
		if IsAgentCall(ctx) {
			p["via"] = "agent"
			if rm := RequestMetaFrom(ctx); rm.TokenName != "" {
				p["client"] = rm.TokenName
			}
		}
		if caller.AppID != owner.AppID {
			p["via"] = caller.Slug
		}
		actor := events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"}
		s.Usage.Add("actions", 1)
		if tx != nil {
			after := func() {}
			err := withServerRole(tx, func() (err error) {
				after, err = s.emitTx(ctx, tx, owner.WorkspaceID, owner.AppID, owner.Slug, "action.executed", actor, p)
				return err
			})
			return after, err
		}
		s.emitAs(ctx, owner.WorkspaceID, owner.AppID, owner.Slug, "action.executed", actor, p)
		return func() {}, nil
	}
}

func (s *Service) runImportedAction(ctx context.Context, rt *appRuntime, ref string, args map[string]any, id *Identity, start time.Time, opts *ActionRunOpts) (*Result, error) {
	res, err := s.runImportedActionInner(ctx, rt, ref, args, id, start, opts)
	s.auditImportedActionCall(ctx, rt, ref, id, err)
	return res, err
}

func (s *Service) auditImportedActionCall(ctx context.Context, rt *appRuntime, ref string, id *Identity, err error) {
	ir, _ := manifest.ParseImport(ref)
	target := ref
	if ir.App != "" && ir.Export != "" {
		target = string(ir.App) + "." + ir.Export
	}
	meta := map[string]any{
		"source_app": rt.Slug,
		"target_app": string(ir.App),
		"action":     ir.Export,
	}
	actorID := ""
	if id != nil {
		actorID = id.UserID
	}
	if err != nil {
		// Never store err.Error(): Postgres details can echo argument values.
		st := 500
		if e, ok := AsError(err); ok {
			st = e.Status
		}
		s.AuditDenied(ctx, rt.WorkspaceID, actorID, "action.import_call", target, st, meta)
		return
	}
	s.Audit(ctx, rt.WorkspaceID, actorID, "", "action.import_call", target, meta)
}

// identityInWorkspace is id with the groups it has in workspace to.
func (s *Service) identityInWorkspace(ctx context.Context, id *Identity, from, to string) *Identity {
	if from != to {
		if li, err := s.LoadIdentity(ctx, id.UserID, to); err == nil {
			return li
		}
	}
	return id
}

func (s *Service) runImportedActionInner(ctx context.Context, rt *appRuntime, ref string, args map[string]any, id *Identity, start time.Time, opts *ActionRunOpts) (*Result, error) {
	declared := false
	for _, im := range rt.M.Imports {
		if im == ref {
			declared = true
		}
	}
	if !declared {
		return nil, errf(404, "%s does not import %s", rt.Slug, ref)
	}
	ir, _ := manifest.ParseImport(ref)
	ex, err := s.appBySlugInWorkspace(ctx, WorkspaceID(rt.WorkspaceID), AppSlug(ir.App))
	if err != nil {
		return nil, err
	}
	e, em, err := exportOf(ctx, s.DB, ex.ID, ir.Export)
	if err != nil {
		return nil, err
	}
	if e == nil || e.Kind != "action" {
		return nil, errf(404, "%s does not export an action named %q", ex.Name, ir.Export)
	}
	_, _, st, err := accessVia(ctx, s.DB, ex.ID, ex.WorkspaceID, e, rt.Slug, rt.WorkspaceID, rt.WorkspaceSlug)
	if err != nil {
		return nil, err
	}
	if st != "approved" {
		if st == "pending" {
			return nil, errf(403, "access to %s is awaiting approval by %s", ref, ex.Name)
		}
		return nil, errf(403, "%s is not shared with %s", ref, rt.Name)
	}
	a := em.Action(ir.Export)
	if a == nil {
		return nil, errf(404, "action %q not found", ir.Export)
	}
	exrt, err := s.runtimeFor(ctx, ex.ID)
	if err != nil {
		return nil, err
	}
	// The exporter's action runs under the exporter's role; the end user's RLS applies.
	idInExporter := s.identityInWorkspace(ctx, id, rt.WorkspaceID, ex.WorkspaceID)
	act := exrt.M.Action(a.ID)
	if err := checkActionRequire(act, idInExporter); err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "a:"+ex.ID+":"+a.ID+":"+rt.AppID+":"+id.UserID, a.RateLimit); err != nil {
		return nil, err
	}
	idemKey := ""
	if opts != nil {
		idemKey = strings.TrimSpace(opts.IdempotencyKey)
	}
	if idemKey != "" {
		// Keys are unique per exporter action: two importing apps must not share one.
		idemKey = rt.AppID + ":" + idemKey
		var done bool
		var res *Result
		res, done, err = s.checkIdempotency(ctx, ex.ID, act.ID, idemKey, hashActionArgs(args))
		if done || err != nil {
			if res != nil {
				res.Ms = float64(time.Since(start).Microseconds()) / 1000
			}
			return res, err
		}
	}
	var res *Result
	if act.Kind == "transaction" {
		res, err = s.execTransaction(ctx, exrt, act, args, idInExporter, s.actionEvent(exrt, rt, act, id), idemKey)
	} else {
		res, err = s.execAction(ctx, exrt, act, args, idInExporter, s.actionEvent(exrt, rt, act, id), rt.AppID)
	}
	if err != nil {
		return nil, err
	}
	res.Ms = float64(time.Since(start).Microseconds()) / 1000
	return res, nil
}

func (s *Service) execAction(ctx context.Context, rt *appRuntime, a *manifest.Action, args map[string]any, id *Identity, emit emitFn, uploadAppID string) (*Result, error) {
	if uploadAppID == "" {
		uploadAppID = rt.AppID
	}
	argMap := map[string]*manifest.Arg{}
	for _, ar := range a.Args {
		argMap[ar.Name] = ar
	}
	for k := range args {
		if argMap[k] == nil {
			return nil, errf(400, "unknown argument %q", k)
		}
	}
	if a.Kind == "call_webhook" {
		res, err := s.callWebhook(ctx, rt, a, args, id)
		if err == nil {
			emit(ctx, nil, res)
		}
		return res, err
	}
	t := rt.M.Table(a.Table)
	if t == nil {
		return nil, errf(500, "table %s missing", a.Table)
	}
	if err := CheckTableAccess(id, t); err != nil {
		return nil, err
	}
	colType := func(name string) string {
		if name == "id" {
			return "uuid"
		}
		if c := t.Column(name); c != nil {
			if c.Type == "file" {
				return "uuid"
			}
			pt, _ := manifest.PGType(c.Type)
			return pt
		}
		return "text"
	}
	isKey := map[string]bool{}
	for _, k := range a.Key {
		isKey[k] = true
	}
	sets, keys := []actionCol{}, []actionCol{}
	var consumedFiles []string
	for _, ar := range a.Args {
		raw, present := args[ar.Name]
		if !present && !isKey[ar.Name] {
			if a.Kind == "merge_data" || (ar.Optional && ar.Default == nil) {
				continue
			}
		}
		if !present && ar.Default == nil && !ar.Optional {
			return nil, errf(400, "argument %q is required", ar.Name)
		}
		var val any
		if ar.Type == "file" {
			if raw == nil {
				if !ar.Optional {
					return nil, errf(400, "argument %q is required", ar.Name)
				}
				raw = "" // an explicit null is "no file", not the string "<nil>"
			}
			sval, err := s.ResolveFileArg(ctx, uploadAppID, ar, fmt.Sprint(raw), id)
			if err != nil {
				return nil, err
			}
			if sval != "" {
				val = sval
				consumedFiles = append(consumedFiles, sval)
			}
		} else {
			v, err := ar.Coerce(raw)
			if err != nil {
				return nil, &Error{Status: 400, Msg: err.Error()}
			}
			if v != nil {
				val = *v
			}
		}
		if isKey[ar.Name] {
			if val == nil {
				return nil, errf(400, "key %q is required", ar.Name)
			}
			keys = append(keys, actionCol{ar.Name, val})
		} else {
			sets = append(sets, actionCol{ar.Name, val})
		}
	}
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(t.Name)
	params := []any{}
	ph := func(col string, v any) string {
		params = append(params, v)
		return fmt.Sprintf("($%d::text)::%s", len(params), colType(col))
	}
	returning := identityMaySelectInsertedRows(id, t)
	insertSQL := func() string {
		cols, vals := []string{}, []string{}
		for _, x := range append(append([]actionCol{}, keys...), sets...) {
			cols = append(cols, manifest.QuoteIdent(x.col))
			vals = append(vals, ph(x.col, x.val))
		}
		ret := ""
		if returning {
			ret = " returning *"
		}
		if len(cols) == 0 {
			return "insert into " + T + " default values" + ret
		}
		return fmt.Sprintf("insert into %s (%s) values (%s)%s", T, strings.Join(cols, ", "), strings.Join(vals, ", "), ret)
	}
	existWhere, existParams := "", []any{}
	if len(keys) > 0 {
		w := []string{}
		for i, k := range keys {
			existParams = append(existParams, k.val)
			w = append(w, fmt.Sprintf("%s = ($%d::text)::%s", manifest.QuoteIdent(k.col), i+1, colType(k.col)))
		}
		existWhere = strings.Join(w, " and ")
	}
	where := func() string {
		w := []string{}
		for _, k := range keys {
			w = append(w, manifest.QuoteIdent(k.col)+" = "+ph(k.col, k.val))
		}
		return strings.Join(w, " and ")
	}
	var sql string
	switch a.Kind {
	case "insert_data":
		if err := s.enforceRowsPerTable(ctx, rt, t.Name); err != nil {
			return nil, err
		}
		sql = insertSQL()
	case "merge_data":
		if len(sets) == 0 {
			return nil, errf(400, "nothing to update")
		}
		set := []string{}
		for _, x := range sets {
			set = append(set, manifest.QuoteIdent(x.col)+" = "+ph(x.col, x.val))
		}
		sql = fmt.Sprintf("update %s set %s where %s returning *", T, strings.Join(set, ", "), where())
	case "delete_data":
		// A real DELETE: the DELETE policy authorizes it, and the table's
		// soft-delete trigger turns it into an archive instead of removing the row.
		sql = fmt.Sprintf("delete from %s where (%s) and deleted_at is null returning id", T, where())
	default:
		return nil, errf(400, "unsupported action kind %s", a.Kind)
	}
	actionTimeout := s.effectiveActionLimits(ctx, rt.WorkspaceID, a.Limits, false)
	tx, err := s.beginSession(ctx, rt, id, false, actionTimeout)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var res *Result
	if a.Kind == "insert_data" && !returning {
		tag, err := tx.Exec(ctx, sql, params...)
		if err != nil {
			return nil, mapPgErr(err)
		}
		if tag.RowsAffected() == 0 {
			return nil, errf(500, "insert did not affect any rows")
		}
		res = insertResultOK()
	} else {
		rows, err := tx.Query(ctx, sql, params...)
		if err != nil {
			return nil, mapPgErr(err)
		}
		res, err = collect(rows, 1000, s.Cfg.MaxResultBytes, true)
		if err != nil {
			return nil, mapPgErr(err)
		}
	}
	if res.RowCount == 0 && a.Kind == "merge_data" && a.Upsert {
		params = params[:0]
		isql := insertSQL()
		if !returning {
			tag, err := tx.Exec(ctx, isql, params...)
			if err != nil {
				return nil, mapPgErr(err)
			}
			if tag.RowsAffected() == 0 {
				return nil, errf(500, "insert did not affect any rows")
			}
			res = insertResultOK()
		} else {
			rows, err := tx.Query(ctx, isql, params...)
			if err != nil {
				return nil, mapPgErr(err)
			}
			if res, err = collect(rows, 1000, s.Cfg.MaxResultBytes, true); err != nil {
				return nil, mapPgErr(err)
			}
		}
	}
	if res.RowCount == 0 && a.Kind != "insert_data" {
		if existWhere == "" {
			return nil, errNotFoundRow()
		}
		if a.Kind == "delete_data" {
			// The trigger cancels the physical delete, so a successful archive
			// reports zero rows. Report it as the deletion the caller asked for.
			archived, err := s.resolveDeleteMiss(ctx, tx, rt, t.Name, existWhere, existParams, id.UserID)
			if err != nil {
				return nil, err
			}
			if archived {
				res.RowCount = 1
			}
		}
		if res.RowCount == 0 {
			if err := s.refuseZeroRows(ctx, tx, rt, t.Name, existWhere, existParams); err != nil {
				return nil, err
			}
		}
	}
	binds := map[string]string{}
	for _, x := range append(append([]actionCol{}, keys...), sets...) {
		if x.val != nil {
			binds[x.col] = fmt.Sprint(x.val)
		}
	}
	if err := s.writeEvents(ctx, tx, rt, a, binds); err != nil {
		return nil, err
	}
	cached, err := s.cacheRows(ctx, tx, rt, a, binds, id)
	if err != nil {
		return nil, err
	}
	if err := s.writeMessages(ctx, tx, rt, a, binds); err != nil {
		return nil, err
	}
	afterCommit, err := emit(ctx, tx, res)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgErr(err)
	}
	afterCommit()
	s.writeCache(ctx, rt, cached)
	for _, fid := range consumedFiles {
		s.MarkUploadConsumed(ctx, fid)
	}
	if a.Kind == "insert_data" {
		s.bumpCachedTableRows(rt.AppID, t.Name, 1)
	}
	cols := columnNamesFromSets(keys, sets)
	rowID := rowIDFromResult(res)
	s.AuditActionMutation(ctx, rt.WorkspaceID, id.UserID, rt.AppID, rt.Slug, a.ID, t.Name, rowID, cols, "ok", 0, id)
	return res, nil
}

var tmplRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.:]+)\s*\}\}`)

func (s *Service) callWebhook(ctx context.Context, rt *appRuntime, a *manifest.Action, args map[string]any, id *Identity) (*Result, error) {
	vals := map[string]string{"user.id": id.UserID, "user.email": id.Email, "user.name": id.Name, "app.slug": rt.Slug}
	for _, ar := range a.Args {
		v, err := ar.Coerce(args[ar.Name])
		if err != nil {
			return nil, &Error{Status: 400, Msg: err.Error()}
		}
		if v != nil {
			vals["args."+ar.Name] = *v
		}
	}
	target, payload, hdrs, signName, err := s.renderSyncWebhookRequest(ctx, rt, a.Request, vals)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return nil, errf(400, "invalid webhook URL")
	}
	// Signing secret comes from the app's declared vault secret, the same path
	// after_commit webhooks use; FLUTICS_SECRET_<NAME> remains a fallback for
	// names that are not declared in the manifest.
	signPlain := ""
	if signName != "" {
		if declaredSecret(rt.M, signName) {
			signPlain, err = s.resolveWebhookSigningSecret(ctx, rt, signName)
			if err != nil {
				return nil, err
			}
		} else if len(config.WebhookSigningSecrets(signName, s.Cfg)) == 0 {
			return nil, errf(500, "webhook signing secret %q is not configured", signName)
		}
	}
	timeout := defaultWebhookTimeout
	if a.Limits != nil && strings.TrimSpace(a.Limits.Timeout) != "" {
		timeout = s.effectiveActionLimits(ctx, rt.WorkspaceID, a.Limits, false)
	}
	method := strings.ToUpper(orDefault(a.Request.Method, "POST"))
	t0 := time.Now()
	got, err := s.doWebhook(ctx, rt.WorkspaceID, method, u, hdrs, payload, signName, signPlain, rt.Slug, a.ID, "", timeout, true)
	status := 0
	var errMsg *string
	if err != nil {
		m := err.Error()
		errMsg = &m
	} else {
		status = got.Status
	}
	s.DB.Exec(ctx, `insert into flutics.webhook_deliveries(app_id, action_id, status, error, duration_ms, org_id)
		values ($1,$2,$3,$4,$5,(select a.org_id from flutics.apps a where a.id = $1))`,
		rt.AppID, a.ID, status, errMsg, time.Since(t0).Milliseconds())
	s.auditAppWebhookCall(ctx, rt.WorkspaceID, rt.Slug, a.ID, id, method, webhookHostname(a.Request.URL),
		webhookWillSign(signName, signPlain, s.Cfg), 0, status, err, false)
	if err != nil {
		return nil, err
	}
	return &Result{
		Columns:  []string{"status", "content_type", "body"},
		Rows:     []map[string]any{{"status": status, "content_type": got.ContentType, "body": got.Body}},
		RowCount: 1,
		Status:   status,
	}, nil
}
