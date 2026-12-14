package marketplace

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Bundle is a downloaded marketplace app version.
type Bundle struct {
	Manifest  []byte
	Bundle    []byte
	SHA256    string
	Signature string
	Kid       string
}

var (
	ErrSHA256Mismatch = errors.New("bundle sha256 mismatch")
	ErrBadSignature   = errors.New("invalid marketplace signature")
	ErrBadBundleB64   = errors.New("invalid bundle encoding")
)

// VerifyBundle recomputes the canonical sha256, checks it matches the attestation,
// then Ed25519-verifies the signature with the key matching kid.
func VerifyBundle(ctx context.Context, keys *KeySet, b Bundle) error {
	if keys == nil {
		return errors.New("marketplace key set required")
	}
	want := strings.TrimSpace(b.SHA256)
	if want == "" {
		return ErrSHA256Mismatch
	}
	got := CanonicalContentSHA256(b.Manifest, b.Bundle)
	if got != want {
		return ErrSHA256Mismatch
	}
	pub, err := keys.resolve(ctx, b.Kid, true)
	if err != nil {
		if errors.Is(err, ErrUnknownKey) {
			return err
		}
		return fmt.Errorf("marketplace keys: %w", err)
	}
	if !VerifySignature(pub, want, b.Signature) {
		return ErrBadSignature
	}
	return nil
}

// DecodeBundleB64 decodes standard or raw base64url bundle payloads from the catalog API.
func DecodeBundleB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadBundleB64
	}
	return raw, nil
}

// SignTestBundle signs content for tests (base64url signature).
func SignTestBundle(priv ed25519.PrivateKey, kid string, manifest, bundle []byte) (sha, sig string) {
	sha = CanonicalContentSHA256(manifest, bundle)
	sigBytes := ed25519.Sign(priv, []byte(signPrefix+sha))
	sig = base64.RawURLEncoding.EncodeToString(sigBytes)
	_ = kid
	return sha, sig
}
