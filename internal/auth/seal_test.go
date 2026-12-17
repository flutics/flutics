package auth

import (
	"bytes"
	"testing"
	"time"
)

func TestKeyRingSealReseal(t *testing.T) {
	a, b := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	plain := []byte(`{"s3.secret_access_key":"x"}`)
	legacy, err := NewKeyRing(a, "").Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewKeyRing(a, b).Open(legacy)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("legacy open: %v", err)
	}
	ringRot := NewKeyRing(b, a).WithSealPrefixed(true)
	sealed, err := ringRot.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if sealed[0] != sealVersion {
		t.Fatalf("expected version prefix, got %x", sealed[0])
	}
	got, err = ringRot.Open(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip: %v %q", err, got)
	}
	got, err = NewKeyRing(b, a).Open(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("previous key decrypt: %v", err)
	}
	resealed, err := ringRot.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if ringRot.NeedsReseal(resealed) {
		t.Fatal("fresh seal should not need reseal")
	}
	if !ringRot.NeedsReseal(legacy) {
		t.Fatal("legacy blob should need reseal")
	}
}

func TestAppTokenKeyRotation(t *testing.T) {
	cur, prev := "cur-key-at-least-32-chars-long-ok!!", "prev-key-at-least-32-chars-long-ok!"
	start := time.Now().Add(-time.Minute)
	ring := NewKeyRing(cur, prev).WithStartedAt(start)
	tok, _, err := ring.SignAppTokenWithLinkEpoch("u1", "a1", "w1", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if ParseJWTKeyID(tok) != FormatKeyID(cur) {
		t.Fatalf("kid mismatch")
	}
	if _, err := ring.ParseAppToken(tok); err != nil {
		t.Fatalf("current parse: %v", err)
	}
	oldRing := NewKeyRing(prev, "").WithStartedAt(start)
	oldTok, _, err := oldRing.SignAppTokenWithLinkEpoch("u1", "a1", "w1", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ring.ParseAppToken(oldTok); err != nil {
		t.Fatalf("parse token signed with previous: %v", err)
	}
	expired := NewKeyRing(cur, prev).WithStartedAt(time.Now().Add(-DefaultPreviousSecretTTL - time.Minute))
	if _, err := expired.ParseAppToken(oldTok); err == nil {
		t.Fatal("expected previous key to expire after TTL")
	}
}

func TestPreviousKeySSOHMAC(t *testing.T) {
	cur, prev := "cur-key-at-least-32-chars-long-ok!!", "prev-key-at-least-32-chars-long-ok!"
	start := time.Now().Add(-DefaultPreviousSecretTTL - time.Minute)
	ring := NewKeyRing(cur, prev).WithStartedAt(start)
	if len(ring.HMACVerifySecrets()) != 1 {
		t.Fatalf("expected only current secret after TTL, got %d", len(ring.HMACVerifySecrets()))
	}
}
