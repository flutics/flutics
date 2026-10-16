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

	"github.com/allanbr/meadow/internal/auth"
	"github.com/allanbr/meadow/internal/manifest"
)

const defaultUploadMax = 8 << 20 // 8 MiB ceiling when manifest omits max_bytes

// DefaultUploadMax is the upload size ceiling when a manifest omits max_bytes.
func DefaultUploadMax() int { return defaultUploadMax }

// StageUpload stores a blob for a declared file argument on an allow_anonymous action.
func (s *Service) StageUpload(ctx context.Context, appID string, field string, contentType string, body io.Reader, maxBytes int, allowedMIME []string, id *Identity) (string, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return "", errf(400, "field is required")
	}
	contentType = strings.TrimSpace(strings.Split(contentType, ";")[0])
	if contentType == "" {
		return "", errf(400, "content type is required")
	}
	if len(allowedMIME) > 0 && !mimeAllowed(contentType, allowedMIME) {
		return "", errf(400, "content type %q is not allowed", contentType)
	}
	if maxBytes <= 0 {
		maxBytes = defaultUploadMax
	}
	if maxBytes > defaultUploadMax {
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
	if len(data) == 0 {
		return "", errf(400, "empty file")
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return "", err
	}
	_ = rt // reserved for future per-app upload prefixes
	var uploadID string
	if err := s.DB.QueryRow(ctx, `select gen_random_uuid()::text`).Scan(&uploadID); err != nil {
		return "", err
	}
	key := fmt.Sprintf("app-uploads/%s/%s", appID, uploadID)
	if err := s.Store.Put(ctx, key, data, contentType); err != nil {
		return "", err
	}
	var linkHash []byte
	if id != nil && id.LinkToken != "" {
		linkHash = auth.HashToken(id.LinkToken)
	}
	_, err = s.DB.Exec(ctx, `insert into meadow.app_uploads(id, app_id, field_name, content_type, byte_size, storage_key, link_token_hash)
		values ($1,$2,$3,$4,$5,$6,$7)`, uploadID, appID, field, contentType, len(data), key, linkHash)
	if err != nil {
		return "", err
	}
	return uploadID, nil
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
	err := s.DB.QueryRow(ctx, `select content_type, byte_size, link_token_hash, consumed_at from meadow.app_uploads
		where id = $1 and app_id = $2 and expires_at > now()`, raw, appID).Scan(&ct, &size, &linkHash, &consumed)
	if noRows(err) {
		return "", errf(400, "unknown or expired upload %q", raw)
	}
	if err != nil {
		return "", err
	}
	if consumed != nil {
		return "", errf(400, "upload already used")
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
	_, err := s.DB.Exec(ctx, `update meadow.app_uploads set consumed_at = now() where id = $1 and consumed_at is null`, uploadID)
	return err
}

// SignedFileURL returns a short-lived URL to stream an upload after access checks.
func (s *Service) SignedFileURL(ctx context.Context, appID, uploadID, secret string, id *Identity) (string, time.Time, error) {
	if err := s.assertFileAccess(ctx, appID, uploadID, id); err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(10 * time.Minute)
	sig := signFileToken(secret, uploadID, exp)
	url := fmt.Sprintf("/api/v1/rt/files/%s?exp=%d&sig=%s", uploadID, exp.Unix(), sig)
	return url, exp, nil
}

func signFileToken(secret, uploadID string, exp time.Time) string {
	mac := hmac.New(sha256.New, []byte("meadow-file:"+secret))
	mac.Write([]byte(uploadID))
	mac.Write([]byte(fmt.Sprintf(":%d", exp.Unix())))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func verifyFileToken(secret, uploadID string, expUnix int64, sig string) bool {
	if time.Now().Unix() > expUnix {
		return false
	}
	want := signFileToken(secret, uploadID, time.Unix(expUnix, 0))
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
	err := s.DB.QueryRow(ctx, `select link_token_hash from meadow.app_uploads where id = $1 and app_id = $2 and expires_at > now()`, uploadID, appID).Scan(&linkHash)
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
func (s *Service) OpenSignedUpload(ctx context.Context, uploadID, secret string, expUnix int64, sig string) ([]byte, string, error) {
	if !verifyFileToken(secret, uploadID, expUnix, sig) {
		return nil, "", errf(403, "invalid or expired file URL")
	}
	var key, ct string
	err := s.DB.QueryRow(ctx, `select storage_key, content_type from meadow.app_uploads where id = $1 and expires_at > now()`, uploadID).Scan(&key, &ct)
	if noRows(err) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	b, err := s.Store.Get(ctx, key)
	if err != nil {
		return nil, "", err
	}
	return b, ct, nil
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
	ex, err := s.appBySlug(ctx, ir.App)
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
