package core

import (
	"testing"
	"time"
)

func TestVerifyFileToken(t *testing.T) {
	secret := "test-secret"
	id := "550e8400-e29b-41d4-a716-446655440000"
	exp := time.Now().Add(5 * time.Minute)
	sig := signFileToken(secret, id, exp)
	if !verifyFileToken(secret, id, exp.Unix(), sig) {
		t.Fatal("expected valid signature")
	}
	if verifyFileToken(secret, id, exp.Unix(), sig+"tamper") {
		t.Fatal("expected invalid signature")
	}
	if verifyFileToken(secret, id, exp.Add(-time.Hour).Unix(), sig) {
		t.Fatal("expected expired signature")
	}
}
