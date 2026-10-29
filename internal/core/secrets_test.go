package core

import (
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/auth"
)

func TestRingPreviousTTLZeroDisablesVerify(t *testing.T) {
	f := setup(t)
	cur, prev := "cur-key-at-least-32-chars-long-ok!!", "prev-key-at-least-32-chars-long-ok!"
	f.s.Cfg.Secret = cur
	f.s.Cfg.PreviousSecret = prev
	f.s.Cfg.PreviousSecretTTL = 0
	start := time.Now().Add(-time.Minute)
	f.s.startedAt = start
	oldRing := auth.NewKeyRing(prev, "").WithStartedAt(start)
	oldTok, _, err := oldRing.SignAppTokenWithLink("u1", "a1", "w1", "")
	must(t, err)
	if _, err := f.s.Ring().ParseAppToken(oldTok); err == nil {
		t.Fatal("TTL=0 should not verify JWT signed with previous secret")
	}
	if len(f.s.Ring().HMACVerifySecrets()) != 1 {
		t.Fatalf("TTL=0 should only HMAC-verify current secret, got %d", len(f.s.Ring().HMACVerifySecrets()))
	}
	plain := []byte(`{"k":"v"}`)
	sealed, err := auth.Encrypt(prev, plain)
	must(t, err)
	got, err := f.s.Ring().Open(sealed)
	must(t, err)
	if string(got) != string(plain) {
		t.Fatalf("Open should still accept previous secret: %q", got)
	}
}
