package marketplace

import (
	"crypto/sha256"
	"encoding/hex"
)

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// CanonicalContentSHA256 is sha256 hex over sha256hex(manifest)+"\n"+sha256hex(bundle).
func CanonicalContentSHA256(manifest []byte, bundle []byte) string {
	if bundle == nil {
		bundle = []byte{}
	}
	canonical := sha256Hex(manifest) + "\n" + sha256Hex(bundle)
	return sha256Hex([]byte(canonical))
}
