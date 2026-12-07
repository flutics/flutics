package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

const defaultUploadMax = 8 << 20 // global ceiling
const uploadChunkSize = 1 << 20

// DefaultUploadMax is the upload size ceiling when a manifest omits max_bytes.
func DefaultUploadMax() int { return defaultUploadMax }

// StageUpload stores a staged file for a declared upload field.
func (s *Service) StageUpload(ctx context.Context, appID, actionRef, field, filename, declaredCT string, body io.Reader, policy *manifest.FileUploadPolicy, id *Identity) (string, error) {
	if policy == nil {
		return "", errf(403, "upload not allowed")
	}
	if err := UploadAudienceOK(policy, id); err != nil {
		return "", err
	}
	field = strings.TrimSpace(field)
	if field == "" {
		return "", errf(400, "field is required")
	}
	maxBytes := policy.MaxBytes
	if maxBytes <= 0 || maxBytes > defaultUploadMax {
		maxBytes = defaultUploadMax
	}
	lim := io.LimitReader(body, int64(maxBytes)+1)
	data, err := io.ReadAll(lim)
	if err != nil {
		return "", err
	}
	if len(data) > maxBytes {
		return "", errf(400, "file exceeds maximum size (%d bytes)", maxBytes)
	}
	ct, err := sniffMIME(data, filename, policy.MimeTypes, policy.Extensions)
	if err != nil {
		return "", err
	}
	_ = declaredCT // sniffed type wins over client header
	actor := uploadActorKey(id)
	var n int
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.app_uploads where app_id = $1 and actor_key = $2 and expires_at > now() and consumed_at is null`,
		appID, actor).Scan(&n); err != nil {
		return "", err
	}
	if n >= policy.MaxFilesPerActor {
		return "", errf(429, "too many staged uploads")
	}
	var wsID string
	if err := s.DB.QueryRow(ctx, `select workspace_id from flutics.apps where id = $1`, appID).Scan(&wsID); err != nil {
		return "", err
	}
	if err := s.enforceUploadQuotas(ctx, appID, wsID, len(data)); err != nil {
		return "", err
	}
	var uploadID string
	if err := s.DB.QueryRow(ctx, `select gen_random_uuid()::text`).Scan(&uploadID); err != nil {
		return "", err
	}
	exp := time.Now().Add(policy.Retention)
	var linkHash []byte
	if id != nil && id.LinkToken != "" {
		linkHash = auth.HashToken(id.LinkToken)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `insert into flutics.app_uploads(id, app_id, field_name, content_type, byte_size, actor_key, link_token_hash, expires_at, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8,(select a.org_id from flutics.apps a where a.id = $2))`, uploadID, appID, field, ct, len(data), actor, linkHash, exp); err != nil {
		return "", err
	}
	if err := writeUploadChunks(ctx, tx, uploadID, data); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	actorID := ""
	if id != nil {
		actorID = id.UserID
	}
	s.Audit(ctx, wsID, actorID, "", "upload.create", uploadID, map[string]any{
		"app_id": appID, "field": field, "bytes": len(data), "content_type": ct,
	})
	return uploadID, nil
}

// DeleteStagedUpload removes an unconsumed staged upload owned by the actor.
func (s *Service) DeleteStagedUpload(ctx context.Context, appID, uploadID string, id *Identity) error {
	actor := uploadActorKey(id)
	var wsID string
	var size int
	var consumed *time.Time
	err := s.DB.QueryRow(ctx, `select u.byte_size, a.workspace_id, u.consumed_at from flutics.app_uploads u
		join flutics.apps a on a.id = u.app_id
		where u.id = $1 and u.app_id = $2 and u.actor_key = $3 and u.expires_at > now()`,
		uploadID, appID, actor).Scan(&size, &wsID, &consumed)
	if noRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if consumed != nil {
		return errf(409, "upload already used")
	}
	tag, err := s.DB.Exec(ctx, `delete from flutics.app_uploads where id = $1`, uploadID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	_ = s.addQuotaUsage(ctx, "app", appID, QuotaUploadCount, -1)
	_ = s.addQuotaUsage(ctx, "app", appID, QuotaStorageBytes, int64(-size))
	actorID := ""
	if id != nil {
		actorID = id.UserID
	}
	s.Audit(ctx, wsID, actorID, "", "upload.delete", uploadID, map[string]any{"app_id": appID, "bytes": size})
	return nil
}

func writeUploadChunks(ctx context.Context, tx pgx.Tx, uploadID string, data []byte) error {
	for part, off := 0, 0; off < len(data); part++ {
		end := off + uploadChunkSize
		if end > len(data) {
			end = len(data)
		}
		chunk := data[off:end]
		if _, err := tx.Exec(ctx, `insert into flutics.app_upload_chunks(upload_id, part, data, org_id)
			values ($1,$2,$3,(select u.org_id from flutics.app_uploads u where u.id = $1))`, uploadID, part, chunk); err != nil {
			return err
		}
		off = end
	}
	return nil
}

func readUploadChunks(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, uploadID string) ([]byte, error) {
	rows, err := db.Query(ctx, `select data from flutics.app_upload_chunks where upload_id = $1 order by part`, uploadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []byte
	for rows.Next() {
		var part []byte
		if err := rows.Scan(&part); err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, rows.Err()
}

func uploadActorKey(id *Identity) string {
	if id == nil {
		return "anon:"
	}
	if id.LinkToken != "" {
		return "link:" + hex.EncodeToString(auth.HashToken(id.LinkToken))
	}
	if id.Kind == "anonymous" {
		return "anon:"
	}
	if id.UserID != "" {
		return "user:" + id.UserID
	}
	return "anon:"
}

func mimeAllowed(ct string, allowed []string) bool {
	ct = strings.ToLower(ct)
	for _, a := range allowed {
		if strings.ToLower(strings.TrimSpace(a)) == ct {
			return true
		}
	}
	return false
}

// ResolveFileArg checks a staged upload may be attached to an action argument.
func (s *Service) ResolveFileArg(ctx context.Context, appID string, arg *manifest.Arg, raw string, id *Identity) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if arg.Required {
			return "", errf(400, "argument %q is required", arg.Name)
		}
		return "", nil
	}
	if len(raw) != 36 || raw[8] != '-' {
		return "", errf(400, "invalid file id for %q", arg.Name)
	}
	var ct string
	var size int
	var linkHash []byte
	var consumed *time.Time
	err := s.DB.QueryRow(ctx, `select content_type, byte_size, link_token_hash, consumed_at from flutics.app_uploads
		where id = $1 and app_id = $2 and expires_at > now()`, raw, appID).Scan(&ct, &size, &linkHash, &consumed)
	if noRows(err) {
		return "", errf(400, "unknown or expired upload %q", raw)
	}
	if err != nil {
		return "", err
	}
	if consumed != nil {
		return "", errf(409, "upload already used")
	}
	if len(arg.MimeTypes) > 0 && !mimeAllowed(ct, arg.MimeTypes) {
		return "", errf(400, "upload content type %q is not allowed for %q", ct, arg.Name)
	}
	if arg.MaxBytes > 0 && size > arg.MaxBytes {
		return "", errf(400, "upload exceeds maximum size for %q", arg.Name)
	}
	if id != nil && id.Kind == "anonymous" {
		if id.LinkToken == "" {
			return "", errf(403, "capability link required")
		}
		want := auth.HashToken(id.LinkToken)
		if len(linkHash) == 0 || !hmac.Equal(linkHash, want) {
			return "", errf(403, "upload does not belong to this link")
		}
	} else if id != nil && id.Kind != "anonymous" && len(linkHash) > 0 {
		return "", errf(403, "upload belongs to a student link")
	}
	return raw, nil
}

// MarkUploadConsumed marks an upload as attached to a row.
func (s *Service) MarkUploadConsumed(ctx context.Context, uploadID string) error {
	_, err := s.DB.Exec(ctx, `update flutics.app_uploads set consumed_at = now() where id = $1 and consumed_at is null`, uploadID)
	return err
}

// SignedFileURL returns a short-lived URL to stream an upload after access checks.
func (s *Service) SignedFileURL(ctx context.Context, appID, uploadID string, id *Identity) (string, time.Time, error) {
	if err := s.assertFileAccess(ctx, appID, uploadID, id); err != nil {
		return "", time.Time{}, err
	}
	var epoch int64
	err := s.DB.QueryRow(ctx, `select w.shares_epoch from flutics.app_uploads u
		join flutics.apps a on a.id = u.app_id
		join flutics.workspaces w on w.id = a.workspace_id
		where u.id = $1 and u.app_id = $2`, uploadID, appID).Scan(&epoch)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(10 * time.Minute)
	sig := signFileToken(s.Cfg.Secret, uploadID, exp, epoch)
	url := fmt.Sprintf("/api/v1/rt/files/%s?exp=%d&sig=%s", uploadID, exp.Unix(), sig)
	return url, exp, nil
}

func signFileToken(secret, uploadID string, exp time.Time, epoch int64) string {
	mac := hmac.New(sha256.New, []byte("flutics-file:"+secret))
	mac.Write([]byte(uploadID))
	mac.Write([]byte(fmt.Sprintf(":%d:%d", exp.Unix(), epoch)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) verifySignedFileToken(uploadID string, expUnix int64, sig string, epoch int64) bool {
	for _, sec := range s.Ring().HMACVerifySecrets() {
		if verifyFileToken(sec, uploadID, expUnix, sig, epoch) {
			return true
		}
	}
	return false
}

func verifyFileToken(secret, uploadID string, expUnix int64, sig string, epoch int64) bool {
	if time.Now().Unix() > expUnix {
		return false
	}
	want := signFileToken(secret, uploadID, time.Unix(expUnix, 0), epoch)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	wantB, err := base64.RawURLEncoding.DecodeString(want)
	if err != nil {
		return false
	}
	return len(got) == len(wantB) && subtle.ConstantTimeCompare(got, wantB) == 1
}

func (s *Service) assertFileAccess(ctx context.Context, appID, uploadID string, id *Identity) error {
	var linkHash []byte
	err := s.DB.QueryRow(ctx, `select link_token_hash from flutics.app_uploads where id = $1 and app_id = $2 and expires_at > now()`, uploadID, appID).Scan(&linkHash)
	if noRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if id == nil || id.Kind != "anonymous" {
		return nil
	}
	if id.LinkToken == "" {
		return errf(403, "capability link required")
	}
	want := auth.HashToken(id.LinkToken)
	if len(linkHash) == 0 || !hmac.Equal(linkHash, want) {
		return errf(403, "forbidden")
	}
	return nil
}

// OpenSignedUpload streams an upload validated by a signed URL (no bearer token).
func (s *Service) OpenSignedUpload(ctx context.Context, uploadID string, expUnix int64, sig string) ([]byte, string, error) {
	var key, ct string
	var epoch int64
	err := s.DB.QueryRow(ctx, `select coalesce(u.storage_key,''), u.content_type, w.shares_epoch
		from flutics.app_uploads u
		join flutics.apps a on a.id = u.app_id
		join flutics.workspaces w on w.id = a.workspace_id
		where u.id = $1 and u.expires_at > now()`, uploadID).Scan(&key, &ct, &epoch)
	if noRows(err) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if !s.verifySignedFileToken(uploadID, expUnix, sig, epoch) {
		return nil, "", errf(403, "invalid or expired file URL")
	}
	if key != "" {
		b, err := s.Store.Get(ctx, key)
		if err != nil {
			return nil, "", err
		}
		return b, ct, nil
	}
	b, err := readUploadChunks(ctx, s.DB, uploadID)
	if err != nil {
		return nil, "", err
	}
	if len(b) == 0 {
		return nil, "", ErrNotFound
	}
	return b, ct, nil
}

// UploadUsageRow is per-app staged upload statistics for admins.
type UploadUsageRow struct {
	AppID  string `json:"app_id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Files  int64  `json:"files"`
	Bytes  int64  `json:"bytes"`
	Active int64  `json:"active"`
}

// UploadUsage returns aggregate upload usage per app.
func (s *Service) UploadUsage(ctx context.Context) ([]UploadUsageRow, error) {
	rows, err := s.DB.Query(ctx, `select a.id, a.slug, a.name,
		count(u.id)::bigint,
		coalesce(sum(u.byte_size),0)::bigint,
		count(u.id) filter (where u.consumed_at is null and u.expires_at > now())::bigint
		from flutics.apps a
		left join flutics.app_uploads u on u.app_id = a.id
		where a.kind = 'app'
		group by a.id, a.slug, a.name
		order by a.slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UploadUsageRow{}
	for rows.Next() {
		var r UploadUsageRow
		if err := rows.Scan(&r.AppID, &r.Slug, &r.Name, &r.Files, &r.Bytes, &r.Active); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FileArgSpec returns MIME allowlist and max bytes for a field name on a declared action.
func FileArgSpec(m *manifest.Manifest, actionID, field string) (*manifest.Arg, error) {
	a := m.Action(actionID)
	if a == nil {
		return nil, errf(400, "unknown action %q", actionID)
	}
	for _, ar := range a.Args {
		if ar.Name == field && ar.Type == "file" {
			return ar, nil
		}
	}
	return nil, errf(400, "unknown file field %q", field)
}

// FileArgForApp resolves a file argument on a local or imported action (app.action).
func (s *Service) FileArgForApp(ctx context.Context, appID, actionRef, field string) (*manifest.Arg, *manifest.Action, error) {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	if !strings.Contains(actionRef, ".") {
		ar, err := FileArgSpec(rt.M, actionRef, field)
		return ar, rt.M.Action(actionRef), err
	}
	declared := false
	for _, im := range rt.M.Imports {
		if im == actionRef {
			declared = true
			break
		}
	}
	if !declared {
		return nil, nil, errf(404, "%s does not import %s", rt.Slug, actionRef)
	}
	ir, _ := manifest.ParseImport(actionRef)
	ex, err := s.appBySlugInWorkspace(ctx, WorkspaceID(rt.WorkspaceID), AppSlug(ir.App))
	if err != nil {
		return nil, nil, err
	}
	e, em, err := exportOf(ctx, s.DB, ex.ID, ir.Export)
	if err != nil || e == nil || e.Kind != "action" {
		return nil, nil, errf(404, "unknown imported action %q", actionRef)
	}
	a := em.Action(ir.Export)
	if a == nil {
		return nil, nil, errf(404, "unknown imported action %q", actionRef)
	}
	for _, ar := range a.Args {
		if ar.Name == field && ar.Type == "file" {
			return ar, a, nil
		}
	}
	return nil, nil, errf(400, "unknown file field %q", field)
}

// LinkTokenHashHex returns the SHA-256 hash of a link token as hex (for tests).
func LinkTokenHashHex(tok string) string {
	return hex.EncodeToString(auth.HashToken(tok))
}
