package auth

import (
	"testing"
	"time"
)

func TestWebhookSignature(t *testing.T) {
	body := []byte(`{"hello":"world"}`)
	now := time.Now().Unix()
	h := SignWebhook("whsec_test", now, body)
	if err := VerifyWebhook("whsec_test", h, body, 0); err != nil {
		t.Fatal(err)
	}
	if VerifyWebhook("other", h, body, 0) == nil {
		t.Fatal("wrong secret accepted")
	}
	if VerifyWebhook("whsec_test", h, []byte(`{}`), 0) == nil {
		t.Fatal("tampered body accepted")
	}
	if VerifyWebhook("whsec_test", SignWebhook("whsec_test", now-3600, body), body, 0) == nil {
		t.Fatal("stale timestamp accepted")
	}
	// Fixed vector (matches the openssl example in the README).
	if got := SignWebhook("secret", 1700000000, []byte("{}")); got != "t=1700000000,v1=b8569b78799ff9e3cbff0fc2d63a33a2b57f3282abd07c37ae5e8e7d79a5f163" {
		t.Fatal(got)
	}
}

func TestWebhookOverlap(t *testing.T) {
	body := []byte(`{"ok":true}`)
	now := time.Now().Unix()
	h := SignWebhookOverlap([]string{"new", "old"}, now, body)
	if err := VerifyWebhook("new", h, body, 0); err != nil {
		t.Fatal(err)
	}
	if err := VerifyWebhook("old", h, body, 0); err != nil {
		t.Fatal(err)
	}
}
