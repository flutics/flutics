package cell

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type handoffClaims struct {
	Iss     string `json:"iss"`
	Aud     string `json:"aud"`
	Sub     string `json:"sub"`
	Email   string `json:"email"`
	Org     string `json:"org"`
	OrgID   string `json:"org_id"`
	OrgRole string `json:"org_role,omitempty"`
	Iat     int64  `json:"iat"`
	Exp     int64  `json:"exp"`
	Jti     string `json:"jti"`
	Return  string `json:"return,omitempty"`
}

func verifyHandoffJWS(compact string, keys map[string]ed25519.PublicKey, iss, aud string, now time.Time) (*handoffClaims, error) {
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
	var c handoffClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, err
	}
	if c.Iss != iss || c.Aud != aud {
		return nil, errors.New("iss/aud mismatch")
	}
	if c.Exp-c.Iat > 60 {
		return nil, errors.New("lifetime too long")
	}
	if now.Unix() > c.Exp+30 || now.Unix() < c.Iat-30 {
		return nil, errors.New("expired")
	}
	for _, req := range []string{c.Sub, c.Email, c.Org, c.OrgID, c.Jti} {
		if strings.TrimSpace(req) == "" {
			return nil, fmt.Errorf("missing claim")
		}
	}
	return &c, nil
}

func parseCPPublicKeys(raw string) (map[string]ed25519.PublicKey, error) {
	out := map[string]ed25519.PublicKey{}
	if raw == "" {
		return out, nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, err
	}
	for kid, b64 := range m {
		raw, err := b64URLDecode(b64)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("bad pubkey for kid %q", kid)
		}
		out[kid] = ed25519.PublicKey(raw)
	}
	return out, nil
}
