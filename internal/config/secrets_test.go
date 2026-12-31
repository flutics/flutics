package config

import "testing"

func TestWebhookSigningSecretsOverlap(t *testing.T) {
	cfg := Config{WebhookSigning: "cur", WebhookSigningPrevious: "prev"}
	got := WebhookSigningSecrets("", cfg)
	if len(got) != 2 || got[0] != "cur" || got[1] != "prev" {
		t.Fatalf("got %v", got)
	}
	t.Setenv("FLUTICS_SECRET_MYHOOK", "action-cur")
	t.Setenv("FLUTICS_SECRET_MYHOOK_PREVIOUS", "action-prev")
	got = WebhookSigningSecrets("myhook", cfg)
	if len(got) != 2 || got[0] != "action-cur" || got[1] != "action-prev" {
		t.Fatalf("action got %v", got)
	}
}

func TestPreviousSecretEnvName(t *testing.T) {
	t.Setenv("FLUTICS_PREVIOUS_SECRET", "old-secret-value")
	cfg := Load()
	if cfg.PreviousSecret != "old-secret-value" {
		t.Fatalf("PreviousSecret: %q", cfg.PreviousSecret)
	}
}

func TestWebhookSigningSecretsHostedCellIgnoresEnv(t *testing.T) {
	t.Setenv("FLUTICS_SECRET_MYHOOK", "action-cur")
	if got := WebhookSigningSecrets("myhook", Config{Cell: Cell{Mode: true}}); len(got) != 0 {
		t.Fatalf("hosted cell resolved %d secrets from the environment", len(got))
	}
}
