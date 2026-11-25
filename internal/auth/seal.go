package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"
)

const sealVersion byte = 0x01

// DefaultPreviousSecretTTL is how long JWT and HMAC verifiers accept FLUTICS_PREVIOUS_SECRET after process start.
const DefaultPreviousSecretTTL = 15 * time.Minute

// KeyRing holds the current and optional previous FLUTICS_SECRET values for
// encryption, JWT signing, and HMAC verification during rotation.
type KeyRing struct {
	Current      string
	Previous     string
	startedAt    time.Time
	previousTTL  time.Duration
	sealPrefixed bool
	rawKey       [32]byte
	rawKeyID     uint32
	useRaw       bool
}

// NewKeyRing builds a key ring from the active and previous secrets.
func NewKeyRing(current, previous string) KeyRing {
	return KeyRing{
		Current:     current,
		Previous:    previous,
		startedAt:   time.Now(),
		previousTTL: DefaultPreviousSecretTTL,
	}
}

// WithStartedAt sets the process start time for previous-key MAC/JWT acceptance.
func (k KeyRing) WithStartedAt(t time.Time) KeyRing {
	k.startedAt = t
	return k
}

// WithPreviousTTL overrides FLUTICS_PREVIOUS_SECRET_TTL for tests.
func (k KeyRing) WithPreviousTTL(d time.Duration) KeyRing {
	k.previousTTL = d
	return k
}

// WithSealPrefixed forces versioned sealed blobs (used by -reseal).
func (k KeyRing) WithSealPrefixed(b bool) KeyRing {
	k.sealPrefixed = b
	return k
}

// RawKeyRing seals with a fixed 32-byte AES key (org DEK); kid is stored in prefixed blobs.
func RawKeyRing(key [32]byte, kid uint32) KeyRing {
	k := KeyRing{useRaw: true, rawKey: key, rawKeyID: kid, sealPrefixed: true}
	return k
}

func (k KeyRing) sealKey() []byte {
	if k.useRaw {
		return k.rawKey[:]
	}
	return encKey(k.Current)
}

func (k KeyRing) sealKeyPrevious() []byte {
	if k.useRaw || k.Previous == "" || k.Previous == k.Current {
		return nil
	}
	return encKey(k.Previous)
}

// KeyID derives a stable 32-bit id from a secret (stored in sealed blobs and JWT kid).
func KeyID(secret string) uint32 {
	h := sha256.Sum256([]byte("flutics-key-id:" + secret))
	return binary.BigEndian.Uint32(h[:4])
}

func (k KeyRing) activeKeyID() uint32 {
	if k.useRaw {
		return k.rawKeyID
	}
	return KeyID(k.Current)
}

func encKey(secret string) []byte {
	h := sha256.Sum256([]byte("flutics-enc:" + secret))
	return h[:]
}

func decryptWithKey(key []byte, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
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

func decryptLegacy(secret string, sealed []byte) ([]byte, error) {
	return decryptWithKey(encKey(secret), sealed)
}

func sealWithKey(key []byte, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

func sealLegacy(secret string, plain []byte) ([]byte, error) {
	return sealWithKey(encKey(secret), plain)
}

func (k KeyRing) usePrefixedSeal() bool {
	if k.sealPrefixed {
		return true
	}
	return k.Previous != "" && k.Previous != k.Current
}

func (k KeyRing) openSecrets() []string {
	if k.useRaw {
		return []string{""}
	}
	if k.Previous != "" && k.Previous != k.Current {
		return []string{k.Current, k.Previous}
	}
	return []string{k.Current}
}

func (k KeyRing) openKeys() [][]byte {
	if k.useRaw {
		return [][]byte{k.rawKey[:]}
	}
	out := [][]byte{encKey(k.Current)}
	if pk := k.sealKeyPrevious(); pk != nil {
		out = append(out, pk)
	}
	return out
}

func (k KeyRing) acceptPreviousVerify() bool {
	if k.Previous == "" || k.Previous == k.Current {
		return false
	}
	if k.previousTTL <= 0 {
		return false
	}
	start := k.startedAt
	if start.IsZero() {
		start = time.Now()
	}
	return time.Since(start) <= k.previousTTL
}

// HMACVerifySecrets returns secrets for SSO state and signed upload URLs (current, then previous within TTL).
func (k KeyRing) HMACVerifySecrets() []string {
	out := []string{k.Current}
	if k.acceptPreviousVerify() {
		out = append(out, k.Previous)
	}
	return out
}

// JWTVerifySecrets returns secrets for HS256 app token verification.
func (k KeyRing) JWTVerifySecrets() []string { return k.HMACVerifySecrets() }

// Seal encrypts plain with the current key (legacy layout by default; prefixed during rotation or reseal).
func (k KeyRing) Seal(plain []byte) ([]byte, error) {
	if !k.useRaw && k.Current == "" {
		return nil, errors.New("no encryption key configured")
	}
	if !k.usePrefixedSeal() {
		return sealWithKey(k.sealKey(), plain)
	}
	body, err := sealWithKey(k.sealKey(), plain)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+4+len(body))
	out[0] = sealVersion
	binary.BigEndian.PutUint32(out[1:5], k.activeKeyID())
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
		for i, key := range k.openKeys() {
			want := k.activeKeyID()
			if !k.useRaw && i < len(k.openSecrets()) {
				sec := k.openSecrets()[i]
				if sec == "" {
					continue
				}
				want = KeyID(sec)
			}
			if want != id {
				continue
			}
			if p, err := decryptWithKey(key, payload); err == nil {
				return p, nil
			}
		}
	}
	var last error
	for i, key := range k.openKeys() {
		if sealed[0] == sealVersion {
			break
		}
		_ = i
		if p, err := decryptWithKey(key, sealed); err == nil {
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

// NeedsReseal reports whether sealed should be re-encrypted under the current key id.
func (k KeyRing) NeedsReseal(sealed []byte) bool {
	if (!k.useRaw && k.Current == "") || len(sealed) == 0 {
		return false
	}
	if sealed[0] != sealVersion || len(sealed) <= 5 {
		return true
	}
	return binary.BigEndian.Uint32(sealed[1:5]) != k.activeKeyID()
}
