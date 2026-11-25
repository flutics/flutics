package orgdek

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"strings"
)

// KEK holds the cell master key material used to wrap org DEKs.
type KEK struct {
	Current  [32]byte
	Previous [32]byte
	hasPrev  bool
}

// LoadKEK reads FLUTICS_CELL_MASTER_KEY and optional FLUTICS_CELL_MASTER_KEY_PREVIOUS.
func LoadKEK() (KEK, error) {
	cur, err := parseKey32(os.Getenv("FLUTICS_CELL_MASTER_KEY"))
	if err != nil {
		return KEK{}, err
	}
	var k KEK
	k.Current = cur
	prevRaw := strings.TrimSpace(os.Getenv("FLUTICS_CELL_MASTER_KEY_PREVIOUS"))
	if prevRaw != "" {
		prev, err := parseKey32(prevRaw)
		if err != nil {
			return KEK{}, err
		}
		k.Previous = prev
		k.hasPrev = true
	}
	return k, nil
}

// EphemeralKEK generates a random KEK for tests.
func EphemeralKEK() (KEK, error) {
	var k KEK
	if _, err := randomRead(k.Current[:]); err != nil {
		return KEK{}, err
	}
	return k, nil
}

func (k KEK) HasPrevious() bool { return k.hasPrev }

func parseKey32(raw string) ([32]byte, error) {
	var out [32]byte
	s := strings.TrimSpace(raw)
	if s == "" {
		return out, errors.New("empty key")
	}
	if dec, err := base64.StdEncoding.DecodeString(s); err == nil && len(dec) == 32 {
		copy(out[:], dec)
		return out, nil
	}
	if dec, err := hex.DecodeString(s); err == nil && len(dec) == 32 {
		copy(out[:], dec)
		return out, nil
	}
	if len(s) == 32 {
		copy(out[:], []byte(s))
		return out, nil
	}
	return out, errors.New("key must be 32 bytes (base64, hex, or raw)")
}
