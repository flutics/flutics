package auth

import (
	"context"
	"testing"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	h, err := HashPassword(context.Background(), "correct horse")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword(context.Background(), h, "correct horse")
	if err != nil || !ok {
		t.Fatalf("verify: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(context.Background(), h, "wrong horse")
	if err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
	if _, err := HashPassword(context.Background(), "short"); err == nil {
		t.Fatal("short password accepted")
	}
}