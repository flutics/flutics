// Package auth holds password hashing (argon2id), opaque token helpers,
// short-lived app tokens (JWT) and secret encryption.
package auth

import (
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

// NewToken returns a random opaque token with a prefix, e.g. flt_pat_xxx.
func NewToken(prefix string) string {
	b := make([]byte, 24)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// NewURLToken returns n random bytes as an unpadded base64url string.
func NewURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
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
	// Epoch is the workspace shares_epoch at signing time. The server rejects a
	// token whose epoch no longer matches, so grant/revoke/member removal take
	// effect on the next request even inside the 5-minute token lifetime (A3/A4).
	Epoch int64 `json:"ep,omitempty"`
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
	return SignAppTokenWithLinkEpoch(secret, userID, appID, wsID, linkToken, 0)
}

// SignAppTokenWithLinkEpoch signs an app token carrying the workspace revocation epoch.
func SignAppTokenWithLinkEpoch(secret, userID, appID, wsID, linkToken string, epoch int64) (string, time.Time, error) {
	return NewKeyRing(secret, "").SignAppTokenWithLinkEpoch(userID, appID, wsID, linkToken, epoch)
}

// SignAppTokenRing signs with the current key and a kid header.
func (k KeyRing) SignAppTokenWithLink(userID, appID, wsID, linkToken string) (string, time.Time, error) {
	return k.SignAppTokenWithLinkEpoch(userID, appID, wsID, linkToken, 0)
}

// SignAppTokenWithLinkEpoch signs with the current key and a kid header.
func (k KeyRing) SignAppTokenWithLinkEpoch(userID, appID, wsID, linkToken string, epoch int64) (string, time.Time, error) {
	exp := time.Now().Add(AppTokenTTL)
	c := AppClaims{
		Workspace: wsID,
		LinkToken: strings.TrimSpace(linkToken),
		Epoch:     epoch,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: userID, Audience: jwt.ClaimStrings{"app:" + appID}, ExpiresAt: jwt.NewNumericDate(exp),
			IssuedAt: jwt.NewNumericDate(time.Now()), Issuer: "flutics", ID: NewToken(""),
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	t.Header["kid"] = fmt.Sprintf("%08x", KeyID(k.Current))
	s, err := t.SignedString([]byte(k.Current))
	return s, exp, err
}

// ParseAppToken validates an app token and returns its claims.
func ParseAppToken(secret, tok string) (*AppClaims, error) {
	return NewKeyRing(secret, "").ParseAppToken(tok)
}

// ParseAppToken validates a token signed with the current or previous key (previous only within TTL).
func (k KeyRing) ParseAppToken(tok string) (*AppClaims, error) {
	kid := ParseJWTKeyID(tok)
	curID := FormatKeyID(k.Current)
	prevID := FormatKeyID(k.Previous)
	if kid != "" {
		if kid == prevID && !k.acceptPreviousVerify() {
			return nil, errors.New("previous signing key expired")
		}
		if kid != curID && kid != prevID {
			return nil, errors.New("unknown signing key")
		}
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("flutics"), jwt.WithExpirationRequired())
	var last error
	for _, sec := range k.JWTVerifySecrets() {
		if sec == "" {
			continue
		}
		c := &AppClaims{}
		t, err := parser.ParseWithClaims(tok, c, func(*jwt.Token) (any, error) { return []byte(sec), nil })
		if err != nil {
			last = err
			continue
		}
		if !t.Valid {
			last = errors.New("invalid token")
			continue
		}
		if len(c.Audience) != 1 || !strings.HasPrefix(c.Audience[0], "app:") {
			return nil, errors.New("invalid audience")
		}
		return c, nil
	}
	if last != nil {
		return nil, last
	}
	return nil, errors.New("invalid token")
}

// Encrypt seals plaintext with AES-256-GCM under secret (legacy layout, no key id).
func Encrypt(secret string, plain []byte) ([]byte, error) {
	return sealLegacy(secret, plain)
}

// Decrypt opens a value sealed by Encrypt or KeyRing.Seal.
func Decrypt(secret string, sealed []byte) ([]byte, error) {
	return NewKeyRing(secret, "").Open(sealed)
}

// ParseJWTKeyID reads the kid header without validating the token.
func ParseJWTKeyID(tok string) string {
	p := jwt.NewParser()
	t, _, err := p.ParseUnverified(tok, jwt.MapClaims{})
	if err != nil {
		return ""
	}
	kid, _ := t.Header["kid"].(string)
	return kid
}

// FormatKeyID returns the kid string for a secret.
func FormatKeyID(secret string) string { return fmt.Sprintf("%08x", KeyID(secret)) }
