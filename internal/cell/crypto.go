package cell

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

func sha256Sum(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// ParseAdminTokenSHA256 decodes FLUTICS_CELL_ADMIN_TOKEN_SHA256.
func ParseAdminTokenSHA256(hexStr string) ([]byte, error) {
	hexStr = strings.TrimSpace(hexStr)
	if len(hexStr) != 64 {
		return nil, errors.New("FLUTICS_CELL_ADMIN_TOKEN_SHA256 must be 64 hex chars")
	}
	return hex.DecodeString(hexStr)
}

func b64URLDecode(s string) ([]byte, error) {
	switch len(s) % 4 {
	case 2:
		s += "=="
	case 3:
		s += "="
	}
	return base64.URLEncoding.DecodeString(s)
}
