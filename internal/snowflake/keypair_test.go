package snowflake

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"
)

func testRSA2048(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestNormalizeAccount(t *testing.T) {
	if NormalizeAccount("xy12345.eu-west-1.aws") != "XY12345" {
		t.Fatal(NormalizeAccount("xy12345.eu-west-1.aws"))
	}
	if NormalizeAccount("org-acct.global") != "ORG-ACCT" {
		t.Fatal(NormalizeAccount("org-acct.global"))
	}
}

func TestKeypairJWTCacheBySecretVersion(t *testing.T) {
	k := &KeypairAuth{Account: "acct.eu-west-1.aws", User: "svc", Key: testRSA2048(t), SecretVersion: 1, Now: func() time.Time { return time.Unix(1000, 0) }}
	t1, _, err := k.Header(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t2, _, err := k.Header(context.Background())
	if err != nil || t1 != t2 {
		t.Fatalf("cache miss")
	}
	k.SecretVersion = 2
	_, _, err = k.Header(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if k.ver != 2 {
		t.Fatalf("ver=%d", k.ver)
	}
}

func TestKeypairJWTExp59Minutes(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	k := &KeypairAuth{Account: "ACCT", User: "U", Key: testRSA2048(t), Now: func() time.Time { return now }}
	_, _, err := k.Header(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !k.exp.After(now.Add(49*time.Minute)) || !k.exp.Before(now.Add(51*time.Minute)) {
		t.Fatalf("cache exp %v", k.exp)
	}
}
