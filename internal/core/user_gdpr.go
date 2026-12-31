package core

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

const (
	userExportMaxAuditRows = 100_000
	userExportMaxAppRows   = 10_000
	userExportMaxBytes     = 64 << 20
)

var anonymizedEmailDomain = "anonymized.invalid"

// UserDataExportSummary counts what was written to a user data export zip.
type UserDataExportSummary struct {
	AuditRows int
	AppTables int
	AppRows   int
	Bytes     int64
	Truncated bool
}

// UserAnonymizeReport lists platform state after pseudonymizing a user.
type UserAnonymizeReport struct {
	UserID              string             `json:"user_id"`
	AnonymizedEmail     string             `json:"anonymized_email"`
	AppReferences       []UserAppReference `json:"app_references"`
	AuditRowsScrubbed   int64              `json:"audit_rows_scrubbed"`
	LegacyAuditScrubbed int64              `json:"legacy_audit_scrubbed"`
}

// UserAppReference is an app table that still holds the user id.
type UserAppReference struct {
	Workspace string `json:"workspace"`
	App       string `json:"app"`
	Table     string `json:"table"`
	Rows      int    `json:"rows"`
}

type gdprAppRef struct {
	ID, WsID, WsSlug, Slug, Schema string
}

// ExportUserData streams a zip of platform-held data for one user (instance admin).
func (s *Service) ExportUserData(ctx context.Context, userID string, w io.Writer) (UserDataExportSummary, error) {
	var sum UserDataExportSummary
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return sum, err
	}
	zw := zip.NewWriter(w)

	profile := map[string]any{
		"id": u.ID, "email": u.Email, "name": u.Name, "kind": u.Kind, "status": u.Status,
		"source": u.Source, "external_id": u.ExternalID, "created_at": u.CreatedAt, "last_active_at": u.LastActiveAt,
	}
	if err := writeZipJSON(zw, "profile.json", profile); err != nil {
		return sum, err
	}
	memberships, err := s.exportUserMemberships(ctx, userID)
	if err != nil {
		return sum, err
	}
	if err := writeZipJSON(zw, "memberships.json", memberships); err != nil {
		return sum, err
	}
	tokens, err := s.exportUserTokens(ctx, userID)
	if err != nil {
		return sum, err
	}
	if err := writeZipJSON(zw, "tokens.json", tokens); err != nil {
		return sum, err
	}

	auditFW, err := zw.Create("audit.jsonl")
	if err != nil {
		return sum, err
	}
	auditRows, truncated, err := s.writeUserAuditExport(ctx, userID, u.Email, auditFW)
	if err != nil {
		return sum, err
	}
	sum.AuditRows = auditRows
	sum.Truncated = truncated

	refs, appRows, err := s.writeUserAppExports(ctx, userID, zw, &sum)
	if err != nil {
		return sum, err
	}
	_ = refs
	sum.AppRows = appRows

	manifestDoc := map[string]any{
		"user_id":     userID,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"truncated":   sum.Truncated,
	}
	if err := writeZipJSON(zw, "manifest.json", manifestDoc); err != nil {
		return sum, err
	}
	return sum, zw.Close()
}

func (s *Service) exportUserMemberships(ctx context.Context, userID string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `select w.id, w.slug, w.name, m.source, m.created_at
		from flutics.workspace_members m
		join flutics.workspaces w on w.id = m.workspace_id
		where m.user_id = $1 order by w.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var wsID, slug, name, source string
		var at time.Time
		if err := rows.Scan(&wsID, &slug, &name, &source, &at); err != nil {
			return nil, err
		}
		members, err := s.ListMembers(ctx, wsID)
		if err != nil {
			return nil, err
		}
		var groups, roles []string
		for _, m := range members {
			if m.ID != userID {
				continue
			}
			for _, g := range m.Groups {
				groups = append(groups, g.Name)
			}
			for _, r := range m.Roles {
				roles = append(roles, r.Name)
			}
			break
		}
		out = append(out, map[string]any{
			"workspace_id": wsID, "workspace_slug": slug, "workspace_name": name,
			"source": source, "joined_at": at, "groups": groups, "roles": roles,
		})
	}
	return out, rows.Err()
}

func (s *Service) exportUserTokens(ctx context.Context, userID string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `select t.id, t.name, t.prefix, t.workspace_id, w.slug, t.scopes, t.created_at, t.expires_at, t.last_used_at, t.revoked_at
		from flutics.api_tokens t left join flutics.workspaces w on w.id = t.workspace_id
		where t.user_id = $1 order by t.created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, name, prefix string
		var wsID, wsSlug *string
		var scopes []string
		var created time.Time
		var exp, used, revoked *time.Time
		if err := rows.Scan(&id, &name, &prefix, &wsID, &wsSlug, &scopes, &created, &exp, &used, &revoked); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "name": name, "prefix": prefix, "workspace_id": wsID, "workspace": wsSlug,
			"scopes": scopes, "created_at": created, "expires_at": exp, "last_used_at": used, "revoked_at": revoked,
		})
	}
	return out, rows.Err()
}

func (s *Service) writeUserAuditExport(ctx context.Context, userID, email string, w io.Writer) (int, bool, error) {
	rows, err := s.DB.Query(ctx, `select e.id, e.ts, e.actor_id::text, e.actor_kind, e.action, e.target_id, e.app_slug,
		e.outcome, e.http_status, coalesce(e.details,'{}'::jsonb)
		from flutics.audit_events e
		where e.actor_id = $1 or e.target_id = $2 or e.details::text ilike $3
		order by e.id limit $4`, userID, email, "%"+escapeILIKE(email)+"%", userExportMaxAuditRows+1)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	n := 0
	truncated := false
	enc := json.NewEncoder(w)
	for rows.Next() {
		if n >= userExportMaxAuditRows {
			truncated = true
			break
		}
		var id int64
		var at time.Time
		var actorID, kind, action, target, app *string
		var outcome string
		var httpSt *int32
		var details []byte
		if err := rows.Scan(&id, &at, &actorID, &kind, &action, &target, &app, &outcome, &httpSt, &details); err != nil {
			return n, truncated, err
		}
		row := map[string]any{"id": id, "at": at, "action": action, "outcome": outcome}
		if actorID != nil {
			row["actor_id"] = *actorID
		}
		if kind != nil {
			row["actor_kind"] = *kind
		}
		if target != nil {
			row["target"] = *target
		}
		if app != nil {
			row["app"] = *app
		}
		if httpSt != nil {
			row["http_status"] = *httpSt
		}
		if len(details) > 0 {
			var meta map[string]any
			_ = json.Unmarshal(details, &meta)
			row["details"] = meta
		}
		if err := enc.Encode(row); err != nil {
			return n, truncated, err
		}
		n++
	}
	return n, truncated, rows.Err()
}

func escapeILIKE(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (s *Service) writeUserAppExports(ctx context.Context, userID string, zw *zip.Writer, sum *UserDataExportSummary) ([]UserAppReference, int, error) {
	apps, err := s.listGDPRApps(ctx)
	if err != nil {
		return nil, 0, err
	}
	var refs []UserAppReference
	totalRows := 0
	for _, ar := range apps {
		rt, err := s.runtimeFor(ctx, ar.ID)
		if err != nil {
			return refs, totalRows, err
		}
		for _, tbl := range rt.M.Tables {
			if tbl == nil {
				continue
			}
			cols := userTypedColumns(tbl)
			if len(cols) == 0 || blockedExportTable(tbl.Name) {
				continue
			}
			rows, err := s.queryAppUserRows(ctx, rt, tbl.Name, cols, userID, userExportMaxAppRows)
			if err != nil {
				return refs, totalRows, err
			}
			if len(rows) == 0 {
				continue
			}
			entry := fmt.Sprintf("apps/%s/%s/%s.json", ar.WsSlug, ar.Slug, tbl.Name)
			if err := writeZipJSON(zw, entry, rows); err != nil {
				return refs, totalRows, err
			}
			sum.AppTables++
			totalRows += len(rows)
			refs = append(refs, UserAppReference{Workspace: ar.WsSlug, App: ar.Slug, Table: tbl.Name, Rows: len(rows)})
		}
	}
	return refs, totalRows, nil
}

func (s *Service) listGDPRApps(ctx context.Context) ([]gdprAppRef, error) {
	rows, err := s.DB.Query(ctx, `select a.id, a.workspace_id, w.slug, a.slug, a.schema_name
		from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id
		where a.current_version_id is not null order by w.slug, a.slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []gdprAppRef
	for rows.Next() {
		var r gdprAppRef
		if err := rows.Scan(&r.ID, &r.WsID, &r.WsSlug, &r.Slug, &r.Schema); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func userTypedColumns(tbl *manifest.Table) []string {
	if tbl == nil {
		return nil
	}
	var cols []string
	for _, c := range tbl.Columns {
		if c != nil && c.Type == "user" {
			cols = append(cols, c.Name)
		}
	}
	return cols
}

func (s *Service) queryAppUserRows(ctx context.Context, rt *appRuntime, table string, userCols []string, userID string, limit int) ([]map[string]any, error) {
	qTable := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	var where []string
	for _, c := range userCols {
		where = append(where, manifest.QuoteIdent(c)+" = ($1::text)::uuid")
	}
	q := fmt.Sprintf(`select to_jsonb(t) from (select * from %s where %s limit %d) t`, qTable, strings.Join(where, " or "), limit)
	tx, err := s.ownerTx(ctx, rt)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Service) countAppUserReferences(ctx context.Context, userID string) ([]UserAppReference, error) {
	apps, err := s.listGDPRApps(ctx)
	if err != nil {
		return nil, err
	}
	var refs []UserAppReference
	for _, ar := range apps {
		rt, err := s.runtimeFor(ctx, ar.ID)
		if err != nil {
			return nil, err
		}
		for _, tbl := range rt.M.Tables {
			if tbl == nil {
				continue
			}
			cols := userTypedColumns(tbl)
			if len(cols) == 0 || blockedExportTable(tbl.Name) {
				continue
			}
			n, err := s.countAppUserRows(ctx, rt, tbl.Name, cols, userID)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				refs = append(refs, UserAppReference{Workspace: ar.WsSlug, App: ar.Slug, Table: tbl.Name, Rows: n})
			}
		}
	}
	return refs, nil
}

func (s *Service) countAppUserRows(ctx context.Context, rt *appRuntime, table string, userCols []string, userID string) (int, error) {
	qTable := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	var where []string
	for _, c := range userCols {
		where = append(where, manifest.QuoteIdent(c)+" = ($1::text)::uuid")
	}
	q := fmt.Sprintf(`select count(*)::int from %s where %s`, qTable, strings.Join(where, " or "))
	tx, err := s.ownerTx(ctx, rt)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var n int
	err = tx.QueryRow(ctx, q, userID).Scan(&n)
	return n, err
}

// AnonymizeUser removes sessions and tokens, strips PII from the user row and
// audit metadata, and drops workspace membership. App rows still keyed by user
// id are reported for follow-up in the owning apps.
func (s *Service) AnonymizeUser(ctx context.Context, userID string) (*UserAnonymizeReport, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(u.Email, "@"+anonymizedEmailDomain) {
		return nil, errf(409, "user is already anonymized")
	}
	refs, err := s.countAppUserReferences(ctx, userID)
	if err != nil {
		return nil, err
	}
	anonEmail := fmt.Sprintf("deleted-%s@%s", strings.ReplaceAll(userID, "-", ""), anonymizedEmailDomain)

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := guardLastActiveAdmin(ctx, tx, userID); err != nil {
		return nil, err
	}
	if err := s.removeAllMembersTx(ctx, tx, userID); err != nil {
		return nil, err
	}
	if err := s.revokeUserAccessTx(ctx, tx, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.user_prefs where user_id = $1`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.password_resets where user_id = $1`, userID); err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, `update flutics.users set
		email = $2, name = 'Deleted user', external_id = null, password_hash = null,
		status = 'suspended', source = 'local', directory_suspended = true
		where id = $1`, userID, anonEmail)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	auditScrubbed, err := scrubUserAuditTx(ctx, tx, userID, u.Email)
	if err != nil {
		return nil, err
	}
	legacyScrubbed, err := scrubLegacyAuditTx(ctx, tx, userID, u.Email)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &UserAnonymizeReport{
		UserID:              userID,
		AnonymizedEmail:     anonEmail,
		AppReferences:       refs,
		AuditRowsScrubbed:   auditScrubbed,
		LegacyAuditScrubbed: legacyScrubbed,
	}, nil
}

func scrubUserAuditTx(ctx context.Context, tx pgx.Tx, userID, email string) (int64, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return 0, nil
	}
	pat := regexp.QuoteMeta(email)
	repl := userID
	tag, err := tx.Exec(ctx, `update flutics.audit_events set
		details = (regexp_replace(coalesce(details, '{}'::jsonb)::text, $2, $1, 'gi'))::jsonb,
		target_id = case when lower(target_id) = lower($4) then $1 else target_id end
		where actor_id = $3::uuid or lower(target_id) = lower($4) or coalesce(details, '{}'::jsonb)::text ilike $5`,
		repl, pat, userID, email, "%"+escapeILIKE(email)+"%")
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func scrubLegacyAuditTx(ctx context.Context, tx pgx.Tx, userID, email string) (int64, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return 0, nil
	}
	pat := regexp.QuoteMeta(email)
	tag, err := tx.Exec(ctx, `update flutics.audit_log set
		actor = case when lower(actor) = lower($4) then $1 else regexp_replace(actor, $2, $1, 'gi') end,
		target = case when lower(target) = lower($4) then $1 else regexp_replace(target, $2, $1, 'gi') end,
		meta = (regexp_replace(coalesce(meta, '{}'::jsonb)::text, $2, $1, 'gi'))::jsonb
		where actor_id = $3::uuid or lower(actor) = lower($4) or lower(target) = lower($4)
		   or coalesce(meta, '{}'::jsonb)::text ilike $5`,
		userID, pat, userID, email, "%"+escapeILIKE(email)+"%")
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func writeZipJSON(zw *zip.Writer, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
