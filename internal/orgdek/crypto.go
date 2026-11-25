package orgdek

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
)

const wrapVersion byte = 0x01

func randomRead(b []byte) (int, error) { return rand.Read(b) }

func aesGCMSeal(key [32]byte, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

func aesGCMOpen(key [32]byte, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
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

// WrapDEK encrypts a 32-byte DEK under the KEK (versioned blob).
func WrapDEK(kek [32]byte, dek [32]byte) ([]byte, error) {
	body, err := aesGCMSeal(kek, dek[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+4+len(body))
	out[0] = wrapVersion
	binary.BigEndian.PutUint32(out[1:5], keyTag(kek))
	copy(out[5:], body)
	return out, nil
}

// UnwrapDEK decrypts a wrapped DEK; tries current KEK then optional previous.
func UnwrapDEK(kek KEK, wrapped []byte) ([32]byte, error) {
	var zero [32]byte
	if len(wrapped) < 6 || wrapped[0] != wrapVersion {
		return zero, errors.New("invalid wrapped dek")
	}
	tag := binary.BigEndian.Uint32(wrapped[1:5])
	payload := wrapped[5:]
	keys := [][32]byte{kek.Current}
	if kek.HasPrevious() {
		keys = append(keys, kek.Previous)
	}
	var last error
	for _, k := range keys {
		if keyTag(k) != tag {
			continue
		}
		plain, err := aesGCMOpen(k, payload)
		if err != nil {
			last = err
			continue
		}
		if len(plain) != 32 {
			return zero, errors.New("dek length")
		}
		var out [32]byte
		copy(out[:], plain)
		return out, nil
	}
	if last != nil {
		return zero, last
	}
	return zero, errors.New("unwrap failed")
}

func keyTag(k [32]byte) uint32 {
	var sum [32]byte
	copy(sum[:], k[:])
	return binary.BigEndian.Uint32(sum[:4]) ^ binary.BigEndian.Uint32(sum[16:20])
}
