package marketplace

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
)

const signPrefix = "flutics-marketplace-v1\n"

// VerifySignature checks a marketplace content signature (base64url).
func VerifySignature(pub ed25519.PublicKey, contentSHA256, sigB64url string) bool {
	sig, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(sigB64url))
	if err != nil {
		return false
	}
	return ed25519.Verify(pub, []byte(signPrefix+contentSHA256), sig)
}
