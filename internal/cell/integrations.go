package cell

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

const (
	typCellRequest  = "flutics-cell-request+jwt"
	maxIntegration  = 5 << 20 // one provider event plus the envelope
	integrationSkew = 30
)

// IntegrationDelivery is one provider event forwarded by the control plane.
// Delivery is at least once: handlers deduplicate.
type IntegrationDelivery struct {
	Provider   string          `json:"provider"`
	Org        string          `json:"org"`
	OrgID      string          `json:"org_id"`
	AccountID  string          `json:"account_id"`
	DeliveryID string          `json:"delivery_id"`
	Event      json.RawMessage `json:"event"`
}

// IntegrationHandler stores a delivery of the org in ctx. Returning nil means stored.
type IntegrationHandler func(ctx context.Context, orgID org.ID, d IntegrationDelivery) error

type cellRequestClaims struct {
	Iss        string `json:"iss"`
	Aud        string `json:"aud"`
	CellID     string `json:"cell_id"`
	Org        string `json:"org"`
	OrgID      string `json:"org_id"`
	BodySHA256 string `json:"body_sha256"`
	Iat        int64  `json:"iat"`
	Exp        int64  `json:"exp"`
	Jti        string `json:"jti"`
}

func verifyCellRequest(compact string, keys map[string]ed25519.PublicKey, iss, cellID string, now time.Time) (*cellRequestClaims, error) {
	parts := strings.Split(compact, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid jws")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	hdrRaw, err := b64URLDecode(parts[0])
	if err != nil || json.Unmarshal(hdrRaw, &hdr) != nil || hdr.Alg != "EdDSA" || hdr.Typ != typCellRequest {
		return nil, errors.New("invalid header")
	}
	pub, ok := keys[hdr.Kid]
	if !ok {
		return nil, errors.New("unknown kid")
	}
	sig, err := b64URLDecode(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, errors.New("bad signature")
	}
	var c cellRequestClaims
	payload, err := b64URLDecode(parts[1])
	if err != nil || json.Unmarshal(payload, &c) != nil {
		return nil, errors.New("invalid payload")
	}
	if iss == "" || cellID == "" || c.Iss != iss || c.Aud != "cell:"+cellID || c.CellID != cellID {
		return nil, errors.New("iss, aud or cell mismatch")
	}
	if c.Exp-c.Iat > 60 {
		return nil, errors.New("lifetime too long")
	}
	if now.Unix() > c.Exp+integrationSkew || now.Unix() < c.Iat-integrationSkew {
		return nil, errors.New("expired")
	}
	if c.Org == "" || c.OrgID == "" || c.BodySHA256 == "" {
		return nil, errors.New("missing claim")
	}
	return &c, nil
}

// integrationEvents accepts a delivery signed by the control plane. Any non-2xx
// answer makes the control plane retry or give up, so 2xx is only sent once stored.
func (a *Admin) integrationEvents(w http.ResponseWriter, r *http.Request) {
	reject := func(status int, code ErrorCode, reason string) {
		slog.WarnContext(r.Context(), "cell integration event rejected", "reason", reason)
		writeErr(w, status, code)
	}
	cfg := a.Svc.Cfg.Cell
	keys, err := parseCPPublicKeys(cfg.CPPublicKeysJSON)
	if err != nil {
		reject(401, ErrUnauthorized, "cp_keys")
		return
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		reject(401, ErrUnauthorized, "missing_token")
		return
	}
	claims, err := verifyCellRequest(strings.TrimSpace(tok), keys, cfg.CPIssuer, cfg.CellID, time.Now())
	if err != nil {
		reject(401, ErrUnauthorized, err.Error())
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIntegration))
	if err != nil {
		reject(http.StatusRequestEntityTooLarge, "too_large", "body")
		return
	}
	sum := sha256.Sum256(body)
	var d IntegrationDelivery
	if claims.BodySHA256 != hex.EncodeToString(sum[:]) || json.Unmarshal(body, &d) != nil ||
		d.Org != claims.Org || d.OrgID != claims.OrgID || d.Provider == "" || d.AccountID == "" || d.DeliveryID == "" {
		reject(401, ErrUnauthorized, "body")
		return
	}
	slug, err := org.ParseSlug(claims.Org)
	if err != nil {
		reject(403, "forbidden", "org_slug")
		return
	}
	o, err := a.Svc.LookupOrgBySlug(a.sys(r.Context()), slug)
	if err != nil || o.Status != org.StatusActive || o.ID.String() != claims.OrgID {
		reject(403, "forbidden", "org")
		return
	}
	jti, err := uuid.Parse(claims.Jti)
	if err != nil {
		reject(401, ErrUnauthorized, "jti")
		return
	}
	// Shares the single-use table of the session handoff.
	if _, err := a.Svc.DB.Exec(a.sys(r.Context()), `delete from flutics.session_handoff_jti where exp < now()`); err != nil {
		a.integrationFailed(w, r, "jti cleanup", err)
		return
	}
	tag, err := a.Svc.DB.Exec(a.sys(r.Context()), `insert into flutics.session_handoff_jti (jti, exp) values ($1,$2) on conflict do nothing`,
		jti, time.Unix(claims.Exp+integrationSkew, 0).UTC())
	if err != nil {
		a.integrationFailed(w, r, "jti store", err)
		return
	}
	if tag.RowsAffected() != 1 {
		reject(401, ErrUnauthorized, "replay")
		return
	}
	handle := a.Integrations[d.Provider]
	if handle == nil {
		reject(http.StatusNotImplemented, "unsupported", "no handler for provider")
		return
	}
	if err := handle(org.WithContext(r.Context(), o.ID), o.ID, d); err != nil {
		a.integrationFailed(w, r, "handler", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Admin) integrationFailed(w http.ResponseWriter, r *http.Request, step string, err error) {
	slog.ErrorContext(r.Context(), "cell integration event failed", "step", step, "error", err)
	writeErr(w, http.StatusInternalServerError, "internal")
}
