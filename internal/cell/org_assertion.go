package cell

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// OrgUserAssertionClaims is a short-lived cell→control-plane org API token.
type OrgUserAssertionClaims struct {
	Iss    string   `json:"iss"`
	Aud    string   `json:"aud"`
	Sub    string   `json:"sub"`
	Email  string   `json:"email"`
	Org    string   `json:"org"`
	OrgID  string   `json:"org_id"`
	CellID string   `json:"cell_id"`
	Perms  []string `json:"perms"`
	Iat    int64    `json:"iat"`
	Exp    int64    `json:"exp"`
	Jti    string   `json:"jti"`
	// BodySHA256 binds the assertion to one request body (integrations routes).
	BodySHA256 string `json:"body_sha256,omitempty"`
}

// LoadBillingAssertionKey reads FLUTICS_CELL_BILLING_ASSERTION_KEY (32-byte seed, base64url).
func LoadBillingAssertionKey() (ed25519.PrivateKey, error) {
	raw := strings.TrimSpace(os.Getenv("FLUTICS_CELL_BILLING_ASSERTION_KEY"))
	if raw == "" {
		return nil, errors.New("billing assertion signing key not configured")
	}
	seed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		seed, err = base64.StdEncoding.DecodeString(raw)
	}
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid billing assertion signing key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// SignOrgUserAssertion mints a compact EdDSA JWS (≤60s lifetime).
func SignOrgUserAssertion(kid string, key ed25519.PrivateKey, c OrgUserAssertionClaims) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("invalid signing key")
	}
	now := time.Now().UTC()
	if c.Iat == 0 {
		c.Iat = now.Unix()
	}
	if c.Exp == 0 {
		c.Exp = c.Iat + 60
	}
	if c.Exp-c.Iat > 60 {
		return "", errors.New("assertion lifetime too long")
	}
	hdr := map[string]string{"alg": "EdDSA", "kid": kid, "typ": "JWT"}
	hb, err := json.Marshal(hdr)
	if err != nil {
		return "", err
	}
	pb, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	seg := b64url(hb) + "." + b64url(pb)
	sig := ed25519.Sign(key, []byte(seg))
	return seg + "." + b64url(sig), nil
}

// VerifyOrgUserAssertion checks signature and required claims (for control plane and tests).
func VerifyOrgUserAssertion(compact string, keys map[string]ed25519.PublicKey, aud, requiredPerm string, now time.Time) (*OrgUserAssertionClaims, error) {
	parts := strings.Split(compact, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid jws")
	}
	hdrRaw, err := b64URLDecode(parts[0])
	if err != nil {
		return nil, err
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil || hdr.Alg != "EdDSA" {
		return nil, errors.New("invalid alg")
	}
	pub, ok := keys[hdr.Kid]
	if !ok {
		return nil, errors.New("unknown kid")
	}
	sigInput := parts[0] + "." + parts[1]
	sig, err := b64URLDecode(parts[2])
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(pub, []byte(sigInput), sig) {
		return nil, errors.New("bad signature")
	}
	payload, err := b64URLDecode(parts[1])
	if err != nil {
		return nil, err
	}
	var c OrgUserAssertionClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, err
	}
	if c.Aud != aud {
		return nil, errors.New("aud mismatch")
	}
	if c.Exp-c.Iat > 60 {
		return nil, errors.New("lifetime too long")
	}
	if now.Unix() > c.Exp+30 || now.Unix() < c.Iat-30 {
		return nil, errors.New("expired")
	}
	for _, req := range []string{c.Sub, c.Org, c.OrgID, c.CellID, c.Jti} {
		if strings.TrimSpace(req) == "" {
			return nil, fmt.Errorf("missing claim")
		}
	}
	hasPerm := false
	for _, p := range c.Perms {
		if p == requiredPerm {
			hasPerm = true
			break
		}
	}
	if !hasPerm {
		return nil, errors.New("missing permission in assertion")
	}
	return &c, nil
}

func b64url(b []byte) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString(b), "=")
}
