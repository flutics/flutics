package config

import (
	"os"
	"strings"
)

// WebhookSigningSecrets returns current and previous HMAC secrets for outbound webhooks.
// signName selects FLUTICS_SECRET_<SIGN> (and _PREVIOUS) when non-empty.
func WebhookSigningSecrets(signName string, cfg Config) []string {
	if signName != "" {
		base := "FLUTICS_SECRET_" + strings.ToUpper(signName)
		cur := strings.TrimSpace(os.Getenv(base))
		prev := strings.TrimSpace(os.Getenv(base + "_PREVIOUS"))
		return dedupeSecrets(cur, prev)
	}
	return dedupeSecrets(cfg.WebhookSigning, cfg.WebhookSigningPrevious)
}

func dedupeSecrets(cur, prev string) []string {
	out := []string{}
	if cur != "" {
		out = append(out, cur)
	}
	if prev != "" && prev != cur {
		out = append(out, prev)
	}
	return out
}
