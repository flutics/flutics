package config

import (
	"strings"
)

// WebhookSigningSecrets returns current and previous HMAC secrets for outbound webhooks.
// signName selects MEADOW_SECRET_<SIGN> (and _PREVIOUS) when non-empty.
func WebhookSigningSecrets(signName string, cfg Config) []string {
	if signName != "" {
		upper := strings.ToUpper(signName)
		cur, _ := LookupSecretEnv(upper)
		prev, _ := LookupSecretEnv(upper + "_PREVIOUS")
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
