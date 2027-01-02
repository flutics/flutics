package auth

import (
	"context"
	"testing"
)

func TestPassword(t *testing.T) {
	ctx := context.Background()
	h, err := HashPassword(ctx, "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(ctx, h, "correct horse"); err != nil || !ok {
		t.Fatalf("right password: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifyPassword(ctx, h, "wrong horse"); err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
	if _, err := HashPassword(ctx, "short"); err == nil {
		t.Fatal("short passwords must be rejected")
	}
}

func TestAppToken(t *testing.T) {
	ring := NewKeyRing("s3cret", "")
	tok, _, err := ring.SignAppTokenWithLinkEpoch("u1", "a1", "w1", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ring.ParseAppToken(tok)
	if err != nil || c.Subject != "u1" || c.Audience[0] != "app:a1" {
		t.Fatalf("parse: %v %+v", err, c)
	}
	if _, err := NewKeyRing("other", "").ParseAppToken(tok); err == nil {
		t.Fatal("wrong secret accepted")
	}
}

func TestEncrypt(t *testing.T) {
	ring := NewKeyRing("k", "")
	s, _ := ring.Seal([]byte("hello"))
	p, err := ring.Open(s)
	if err != nil || string(p) != "hello" {
		t.Fatal(err)
	}
	if _, err := NewKeyRing("other", "").Open(s); err == nil {
		t.Fatal("wrong key decrypted")
	}
}

// A legacy blob's first (nonce) byte equals sealVersion about 1 time in 256.
func TestOpenLegacyBlobStartingWithVersionByte(t *testing.T) {
	ring := NewKeyRing("k", "")
	for i := 0; i < 5000; i++ {
		s, _ := ring.Seal([]byte("hello"))
		if s[0] != sealVersion {
			continue
		}
		if p, err := ring.Open(s); err != nil || string(p) != "hello" {
			t.Fatalf("open: %v", err)
		}
		return
	}
	t.Skip("no blob started with the version byte")
}
