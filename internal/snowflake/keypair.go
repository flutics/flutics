package snowflake

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// KeypairAuth implements Snowflake key-pair JWT auth.
type KeypairAuth struct {
	Account       string
	User          string
	Key           *rsa.PrivateKey
	SecretVersion int
	Now           func() time.Time

	mu     sync.Mutex
	cached string
	exp    time.Time
	ver    int
}

func ParsePKCS8PrivateKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("invalid PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok || rk.Size()*8 < 2048 {
		return nil, fmt.Errorf("RSA key must be >= 2048 bits")
	}
	return rk, nil
}

// NormalizeAccount uppercases and strips region/cloud suffixes for JWT iss/sub.
func NormalizeAccount(account string) string {
	a := strings.ToUpper(strings.TrimSpace(account))
	a = strings.TrimSuffix(a, ".GLOBAL")
	if i := strings.Index(a, "."); i > 0 {
		a = a[:i]
	}
	return a
}

func (k *KeypairAuth) Header(ctx context.Context) (string, string, error) {
	_ = ctx
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if k.Now != nil {
		now = k.Now()
	}
	if k.cached != "" && now.Before(k.exp) && k.ver == k.SecretVersion {
		return k.cached, "KEYPAIR_JWT", nil
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&k.Key.PublicKey)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(pubDER)
	fp := base64.StdEncoding.EncodeToString(sum[:])
	acct := NormalizeAccount(k.Account)
	user := strings.ToUpper(strings.TrimSpace(k.User))
	iss := acct + "." + user + ".SHA256:" + fp
	sub := acct + "." + user
	exp := now.Add(59 * time.Minute)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": iss,
		"sub": sub,
		"iat": now.Unix(),
		"exp": exp.Unix(),
	})
	s, err := tok.SignedString(k.Key)
	if err != nil {
		return "", "", err
	}
	k.cached = s
	k.exp = now.Add(50 * time.Minute)
	k.ver = k.SecretVersion
	return s, "KEYPAIR_JWT", nil
}

// StaticTokenAuth is for tests.
type StaticTokenAuth struct{ Token, Type string }

func (s StaticTokenAuth) Header(context.Context) (string, string, error) {
	return s.Token, s.Type, nil
}
