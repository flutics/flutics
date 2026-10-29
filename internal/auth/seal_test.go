package auth

import (
	"bytes"
	"testing"
)

func TestKeyRingSealReseal(t *testing.T) {
	a, b := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ringA := NewKeyRing(a, "")
	plain := []byte(`{"s3.secret_access_key":"x"}`)
	sealed, err := ringA.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if sealed[0] != sealVersion {
		t.Fatalf("expected version prefix, got %x", sealed[0])
	}
	got, err := ringA.Open(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("round trip: %v %q", err, got)
	}
	legacy, err := Encrypt(a, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err = NewKeyRing(a, b).Open(legacy)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("legacy open: %v", err)
	}
	ringB := NewKeyRing(b, a)
	got, err = ringB.Open(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("previous key decrypt: %v", err)
	}
	resealed, err := ringB.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if ringB.NeedsReseal(resealed) {
		t.Fatal("fresh seal should not need reseal")
	}
	if !ringB.NeedsReseal(sealed) {
		t.Fatal("old key id should need reseal")
	}
}

func TestAppTokenKeyRotation(t *testing.T) {
	cur, prev := "cur-key-at-least-32-chars-long-ok!!", "prev-key-at-least-32-chars-long-ok!"
	ring := NewKeyRing(cur, prev)
	tok, _, err := ring.SignAppTokenWithLink("u1", "a1", "w1", "")
	if err != nil {
		t.Fatal(err)
	}
	if ParseJWTKeyID(tok) != FormatKeyID(cur) {
		t.Fatalf("kid mismatch")
	}
	if _, err := NewKeyRing(cur, prev).ParseAppToken(tok); err != nil {
		t.Fatalf("current parse: %v", err)
	}
	if _, err := NewKeyRing(prev, "").ParseAppToken(tok); err == nil {
		t.Fatal("expected fail without previous")
	}
	oldRing := NewKeyRing(prev, "")
	oldTok, _, err := oldRing.SignAppTokenWithLink("u1", "a1", "w1", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ring.ParseAppToken(oldTok); err != nil {
		t.Fatalf("parse token signed with previous: %v", err)
	}
}
