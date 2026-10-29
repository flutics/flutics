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
	Account string
	User    string
	Key     *rsa.PrivateKey
	Now     func() time.Time

	mu     sync.Mutex
	cached string
	exp    time.Time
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

func (k *KeypairAuth) Header(ctx context.Context) (string, string, error) {
	_ = ctx
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if k.Now != nil {
		now = k.Now()
	}
	if k.cached != "" && now.Before(k.exp) {
		return k.cached, "KEYPAIR_JWT", nil
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&k.Key.PublicKey)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(pubDER)
	fp := base64.StdEncoding.EncodeToString(sum[:])
	iss := strings.ToUpper(k.Account) + "." + strings.ToUpper(k.User) + ".SHA256:" + fp
	exp := now.Add(50 * time.Minute)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": iss,
		"sub": strings.ToUpper(k.Account) + "." + strings.ToUpper(k.User),
		"iat": now.Unix(),
		"exp": exp.Unix(),
	})
	s, err := tok.SignedString(k.Key)
	if err != nil {
		return "", "", err
	}
	k.cached = s
	k.exp = exp
	return s, "KEYPAIR_JWT", nil
}

// StaticTokenAuth is for tests.
type StaticTokenAuth struct{ Token, Type string }

func (s StaticTokenAuth) Header(context.Context) (string, string, error) {
	return s.Token, s.Type, nil
}
