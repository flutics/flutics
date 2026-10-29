package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

const sealVersion byte = 0x01

// KeyRing holds the current and optional previous MEADOW_SECRET values for
// encryption, JWT signing, and HMAC verification during rotation.
type KeyRing struct {
	Current  string
	Previous string
}

// NewKeyRing builds a key ring from the active and previous secrets.
func NewKeyRing(current, previous string) KeyRing {
	return KeyRing{Current: current, Previous: previous}
}

// KeyID derives a stable 32-bit id from a secret (stored in sealed blobs and JWT kid).
func KeyID(secret string) uint32 {
	h := sha256.Sum256([]byte("meadow-key-id:" + secret))
	return binary.BigEndian.Uint32(h[:4])
}

func encKey(secret string) []byte {
	h := sha256.Sum256([]byte("meadow-enc:" + secret))
	return h[:]
}

func decryptLegacy(secret string, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(encKey(secret))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
}

// Seal encrypts plain with the current key and a version/key-id prefix.
func (k KeyRing) Seal(plain []byte) ([]byte, error) {
	if k.Current == "" {
		return nil, errors.New("no encryption key configured")
	}
	block, err := aes.NewCipher(encKey(k.Current))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	body := gcm.Seal(nonce, nonce, plain, nil)
	out := make([]byte, 1+4+len(body))
	out[0] = sealVersion
	binary.BigEndian.PutUint32(out[1:5], KeyID(k.Current))
	copy(out[5:], body)
	return out, nil
}

// Open decrypts a sealed blob with the current or previous key (legacy blobs included).
func (k KeyRing) Open(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errors.New("empty ciphertext")
	}
	if sealed[0] == sealVersion && len(sealed) > 5 {
		id := binary.BigEndian.Uint32(sealed[1:5])
		payload := sealed[5:]
		for _, sec := range k.secrets() {
			if sec == "" {
				continue
			}
			if KeyID(sec) != id {
				continue
			}
			if p, err := decryptLegacy(sec, payload); err == nil {
				return p, nil
			}
		}
	}
	var last error
	for _, sec := range k.secrets() {
		if sec == "" {
			continue
		}
		if p, err := decryptLegacy(sec, sealed); err == nil {
			return p, nil
		} else {
			last = err
		}
	}
	if last != nil {
		return nil, last
	}
	return nil, errors.New("decrypt failed")
}

func (k KeyRing) secrets() []string {
	if k.Previous != "" && k.Previous != k.Current {
		return []string{k.Current, k.Previous}
	}
	return []string{k.Current}
}

// HMACSecrets returns secrets for SSO state cookies (current first).
func (k KeyRing) HMACSecrets() []string { return k.secrets() }

// JWTSecrets returns secrets for HS256 app tokens (current first).
func (k KeyRing) JWTSecrets() []string { return k.secrets() }

// NeedsReseal reports whether sealed should be re-encrypted under the current key id.
func (k KeyRing) NeedsReseal(sealed []byte) bool {
	if k.Current == "" || len(sealed) == 0 {
		return false
	}
	if sealed[0] != sealVersion || len(sealed) <= 5 {
		return true
	}
	return binary.BigEndian.Uint32(sealed[1:5]) != KeyID(k.Current)
}
