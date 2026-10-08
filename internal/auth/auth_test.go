package auth

import "testing"

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(h, "correct horse") || VerifyPassword(h, "wrong horse") {
		t.Fatal("verify mismatch")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short passwords must be rejected")
	}
}

func TestAppToken(t *testing.T) {
	tok, _, err := SignAppToken("s3cret", "u1", "a1", "w1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseAppToken("s3cret", tok)
	if err != nil || c.Subject != "u1" || c.Audience[0] != "app:a1" {
		t.Fatalf("parse: %v %+v", err, c)
	}
	if _, err := ParseAppToken("other", tok); err == nil {
		t.Fatal("wrong secret accepted")
	}
}

func TestEncrypt(t *testing.T) {
	s, _ := Encrypt("k", []byte("hello"))
	p, err := Decrypt("k", s)
	if err != nil || string(p) != "hello" {
		t.Fatal(err)
	}
	if _, err := Decrypt("other", s); err == nil {
		t.Fatal("wrong key decrypted")
	}
}
