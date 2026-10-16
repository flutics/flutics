// Package auth holds password hashing (argon2id), opaque token helpers,
// short-lived app tokens (JWT) and secret encryption.
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

// HashPassword returns a PHC-formatted argon2id hash.
func HashPassword(pw string) (string, error) {
	if len(pw) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword checks pw against an argon2id hash in constant time.
func VerifyPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

var dummyHash, _ = HashPassword("not-a-real-password")

// BurnTime runs a verification against a dummy hash (timing equalization for unknown users).
func BurnTime(pw string) { VerifyPassword(dummyHash, pw) }

// NewToken returns a random opaque token with a prefix, e.g. mdw_pat_xxx.
func NewToken(prefix string) string {
	b := make([]byte, 24)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// HashToken hashes an opaque token for storage.
func HashToken(tok string) []byte {
	h := sha256.Sum256([]byte(tok))
	return h[:]
}

// AppClaims are carried by short-lived per-app tokens handed to sandboxed iframes.
type AppClaims struct {
	Workspace string `json:"ws"`
	LinkToken string `json:"lnk,omitempty"` // capability link for anonymous public apps
	jwt.RegisteredClaims
}

// AppTokenTTL is the lifetime of an app token.
const AppTokenTTL = 5 * time.Minute

// SignAppToken creates a JWT scoped to one app (aud=app:{id}).
func SignAppToken(secret, userID, appID, wsID string) (string, time.Time, error) {
	return SignAppTokenWithLink(secret, userID, appID, wsID, "")
}

// SignAppTokenWithLink optionally embeds a capability link token for anonymous public apps.
func SignAppTokenWithLink(secret, userID, appID, wsID, linkToken string) (string, time.Time, error) {
	exp := time.Now().Add(AppTokenTTL)
	c := AppClaims{
		Workspace: wsID,
		LinkToken: strings.TrimSpace(linkToken),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: userID, Audience: jwt.ClaimStrings{"app:" + appID}, ExpiresAt: jwt.NewNumericDate(exp),
			IssuedAt: jwt.NewNumericDate(time.Now()), Issuer: "meadow", ID: NewToken(""),
		},
	}
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
	return s, exp, err
}

// ParseAppToken validates an app token and returns its claims.
func ParseAppToken(secret, tok string) (*AppClaims, error) {
	c := &AppClaims{}
	_, err := jwt.ParseWithClaims(tok, c, func(t *jwt.Token) (any, error) { return []byte(secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("meadow"), jwt.WithExpirationRequired())
	if err != nil {
		return nil, err
	}
	if len(c.Audience) != 1 || !strings.HasPrefix(c.Audience[0], "app:") {
		return nil, errors.New("invalid audience")
	}
	return c, nil
}

func key(secret string) []byte {
	h := sha256.Sum256([]byte("meadow-enc:" + secret))
	return h[:]
}

// Encrypt seals plaintext with AES-256-GCM.
func Encrypt(secret string, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key(secret))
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

// Decrypt opens a value sealed by Encrypt.
func Decrypt(secret string, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(key(secret))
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
