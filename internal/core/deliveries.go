package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const deliveryField = "$delivery"

// DeliveryMaxBytes is the size limit for SDK file save/open uploads.
const DeliveryMaxBytes = 20 << 20

const deliveryTTL = 10 * time.Minute

// DeliveryMIMEs are allowed content types for SDK deliveries.
var DeliveryMIMEs = []string{
	"application/pdf",
	"text/csv",
	"image/png",
	"application/json",
}

var deliveryTextByExt = map[string]string{
	".csv":  "text/csv",
	".json": "application/json",
}

// sniffDeliveryMIME validates SDK delivery bytes. Binary types must match sniffing;
// text/csv and application/json may be declared when bytes sniff as generic text.
func sniffDeliveryMIME(data []byte, filename, declaredCT string) (string, error) {
	if len(data) == 0 {
		return "", errf(400, "empty file")
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	switch detected {
	case "application/pdf", "image/png":
		if !mimeAllowed(detected, DeliveryMIMEs) {
			return "", errf(400, "content type %q is not allowed", detected)
		}
		return detected, nil
	}
	if deliveryTextSniff(detected) {
		return deliveryDeclaredTextMIME(data, filename, declaredCT)
	}
	if mimeAllowed(detected, DeliveryMIMEs) {
		return detected, nil
	}
	return "", errf(400, "content type %q is not allowed", detected)
}

func deliveryTextSniff(detected string) bool {
	if detected == "text/plain" {
		return true
	}
	return strings.HasPrefix(detected, "text/") && detected != "text/csv"
}

func deliveryDeclaredTextMIME(data []byte, filename, declaredCT string) (string, error) {
	declared := strings.ToLower(strings.TrimSpace(strings.Split(declaredCT, ";")[0]))
	if !mimeAllowed(declared, DeliveryMIMEs) || (declared != "text/csv" && declared != "application/json") {
		return "", errf(400, "content type %q is not allowed", declared)
	}
	ext := strings.ToLower(filepath.Ext(filename))
	wantExt := ""
	for e, mime := range deliveryTextByExt {
		if mime == declared {
			wantExt = e
			break
		}
	}
	if ext != wantExt {
		return "", errf(400, "file extension is not allowed")
	}
	if bytesContainsNUL(data) || !utf8.Valid(data) {
		return "", errf(400, "text content must be valid UTF-8")
	}
	if declared == "application/json" && !json.Valid(data) {
		return "", errf(400, "invalid JSON")
	}
	if declared == "text/csv" {
		return "text/csv; charset=utf-8", nil
	}
	return "application/json", nil
}

func bytesContainsNUL(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

// StageSDKDelivery stores bytes for a short-lived signed download/open URL.
func (s *Service) StageSDKDelivery(ctx context.Context, appID, filename, declaredCT string, body io.Reader, id *Identity) (string, error) {
	filename = sanitizeDownloadName(filename)
	if filename == "" {
		return "", errf(400, "filename is required")
	}
	lim := io.LimitReader(body, int64(DeliveryMaxBytes)+1)
	data, err := io.ReadAll(lim)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errf(400, "empty body")
	}
	if len(data) > DeliveryMaxBytes {
		return "", errf(400, "file exceeds maximum size (%d bytes)", DeliveryMaxBytes)
	}
	ct, err := sniffDeliveryMIME(data, filename, declaredCT)
	if err != nil {
		return "", err
	}
	actor := uploadActorKey(id)
	var n int
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.app_uploads where app_id = $1 and actor_key = $2 and field_name = $3 and expires_at > now()`,
		appID, actor, deliveryField).Scan(&n); err != nil {
		return "", err
	}
	if n >= 20 {
		return "", errf(429, "too many pending file deliveries")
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
	exp := time.Now().Add(deliveryTTL)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `insert into flutics.app_uploads(id, app_id, field_name, content_type, byte_size, actor_key, expires_at, download_name, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8,(select a.org_id from flutics.apps a where a.id = $2))`, uploadID, appID, deliveryField, ct, len(data), actor, exp, filename); err != nil {
		return "", err
	}
	if err := writeUploadChunks(ctx, tx, uploadID, data); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return uploadID, nil
}

// SignedDeliveryURL returns a short-lived URL to download or open a staged delivery.
func (s *Service) SignedDeliveryURL(ctx context.Context, appID, uploadID, disposition string) (string, time.Time, string, error) {
	disposition = strings.ToLower(strings.TrimSpace(disposition))
	if disposition != "attachment" && disposition != "inline" {
		return "", time.Time{}, "", errf(400, "invalid disposition")
	}
	var ct, name string
	var epoch int64
	err := s.DB.QueryRow(ctx, `select u.content_type, u.download_name, w.shares_epoch
		from flutics.app_uploads u
		join flutics.apps a on a.id = u.app_id
		join flutics.workspaces w on w.id = a.workspace_id
		where u.id = $1 and u.app_id = $2 and u.field_name = $3 and u.expires_at > now()`, uploadID, appID, deliveryField).Scan(&ct, &name, &epoch)
	if noRows(err) {
		return "", time.Time{}, "", ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, "", err
	}
	exp := time.Now().Add(deliveryTTL)
	sig := signDeliveryToken(s.Cfg.Secret, uploadID, exp, disposition, epoch)
	url := fmt.Sprintf("/api/v1/rt/deliveries/%s?exp=%d&disp=%s&sig=%s", uploadID, exp.Unix(), disposition, sig)
	return url, exp, name, nil
}

// OpenSignedDelivery streams a delivery validated by a signed URL.
func (s *Service) OpenSignedDelivery(ctx context.Context, uploadID string, expUnix int64, disposition, sig string) ([]byte, string, string, error) {
	var key, ct, name string
	var epoch int64
	err := s.DB.QueryRow(ctx, `select coalesce(u.storage_key,''), u.content_type, coalesce(u.download_name,''), w.shares_epoch
		from flutics.app_uploads u
		join flutics.apps a on a.id = u.app_id
		join flutics.workspaces w on w.id = a.workspace_id
		where u.id = $1 and u.field_name = $2 and u.expires_at > now()`, uploadID, deliveryField).Scan(&key, &ct, &name, &epoch)
	if noRows(err) {
		return nil, "", "", ErrNotFound
	}
	if err != nil {
		return nil, "", "", err
	}
	if !s.verifySignedDeliveryToken(uploadID, expUnix, disposition, sig, epoch) {
		return nil, "", "", errf(403, "invalid or expired file URL")
	}
	var data []byte
	if key != "" {
		data, err = s.Store.Get(ctx, key)
	} else {
		data, err = readUploadChunks(ctx, s.DB, uploadID)
	}
	if err != nil {
		return nil, "", "", err
	}
	if len(data) == 0 {
		return nil, "", "", ErrNotFound
	}
	if name == "" {
		name = uploadID
	}
	return data, ct, name, nil
}

func signDeliveryToken(secret, uploadID string, exp time.Time, disposition string, epoch int64) string {
	mac := hmac.New(sha256.New, []byte("flutics-delivery:"+secret))
	mac.Write([]byte(uploadID))
	mac.Write([]byte(fmt.Sprintf(":%d:%s:%d", exp.Unix(), disposition, epoch)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func verifyDeliveryToken(secret, uploadID string, expUnix int64, disposition, sig string, epoch int64) bool {
	if time.Now().Unix() > expUnix {
		return false
	}
	want := signDeliveryToken(secret, uploadID, time.Unix(expUnix, 0), disposition, epoch)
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

func (s *Service) verifySignedDeliveryToken(uploadID string, expUnix int64, disposition, sig string, epoch int64) bool {
	for _, sec := range s.Ring().HMACVerifySecrets() {
		if verifyDeliveryToken(sec, uploadID, expUnix, disposition, sig, epoch) {
			return true
		}
	}
	return false
}

func sanitizeDownloadName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	name = path.Base(name)
	if name == "." || name == ".." {
		return ""
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}
