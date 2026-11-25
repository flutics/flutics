package config

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/publicsuffix"
)

// IsProduction reports whether FLUTICS_ENV requests strict startup checks.
func IsProduction(env string) bool {
	return strings.EqualFold(strings.TrimSpace(env), "production")
}

// ValidateProduction returns an error listing every failed check when cfg was
// loaded with FLUTICS_ENV=production.
func ValidateProduction(cfg Config) error {
	var problems []string
	add := func(msg string) { problems = append(problems, msg) }

	if cfg.Secret == DevSecret || len(cfg.Secret) < 32 {
		add("FLUTICS_SECRET must be a random value of at least 32 characters (not the development default)")
	}
	if cfg.Cell.Mode && !cfg.Cell.KEKConfigured {
		add("FLUTICS_CELL_MODE requires FLUTICS_CELL_MASTER_KEY (32-byte key, base64 or hex)")
	}
	if cfg.PreviousSecret != "" {
		if cfg.PreviousSecret == DevSecret || len(cfg.PreviousSecret) < 32 {
			add("FLUTICS_PREVIOUS_SECRET must be a random value of at least 32 characters (not the development default)")
		}
	}

	pub, err := parseHTTPSURL(cfg.PublicURL, "FLUTICS_PUBLIC_URL")
	if err != nil {
		add(err.Error())
	}
	content, err := parseHTTPSURL(cfg.ContentURL, "FLUTICS_CONTENT_URL")
	if err != nil {
		add(err.Error())
	}
	if pub != nil && content != nil {
		if strings.EqualFold(pub.Host, content.Host) {
			add("FLUTICS_CONTENT_URL must not use the same host as FLUTICS_PUBLIC_URL")
		}
		pubReg, _ := publicsuffix.EffectiveTLDPlusOne(pub.Hostname())
		contentReg, _ := publicsuffix.EffectiveTLDPlusOne(content.Hostname())
		if pubReg != "" && contentReg != "" && strings.EqualFold(pubReg, contentReg) {
			add(fmt.Sprintf("FLUTICS_CONTENT_URL must use a different registrable domain from FLUTICS_PUBLIC_URL (both are %q)", pubReg))
		}
	}

	if !dbSSLModeOK(cfg) {
		if cfg.DBAllowInsecure {
			add("FLUTICS_DB_ALLOW_INSECURE is set but DATABASE_URL does not use sslmode=disable")
		} else {
			add("DATABASE_URL (or FLUTICS_DATABASE_URL) must use TLS (sslmode=require, verify-ca, or verify-full), set FLUTICS_DB_IAM_AUTH=true, or set FLUTICS_DB_ALLOW_INSECURE=true with sslmode=disable for a private network")
		}
	}
	if cfg.HSTSMaxAgeInvalid {
		add("FLUTICS_HSTS_MAX_AGE must be a non-negative integer")
	}

	if cfg.Seed {
		add("FLUTICS_SEED must not be enabled in production")
	}
	if cfg.InsecureCookies {
		add("FLUTICS_INSECURE_COOKIES must not be set in production")
	}
	if cfg.DisableRateLimit {
		add("FLUTICS_DISABLE_RATE_LIMIT must not be set in production")
	}
	if cfg.LogLevel == "debug" {
		add("FLUTICS_LOG_LEVEL=debug is not allowed in production")
	}
	if cfg.Metrics && cfg.MetricsToken == "" {
		add("FLUTICS_METRICS_TOKEN must be set when FLUTICS_METRICS=on in production")
	}
	if cfg.LogFormat != "json" && cfg.LogFormat != "text" {
		add("FLUTICS_LOG_FORMAT must be json or text")
	}
	if cfg.RateLimitBackend == "memory" || (cfg.RateLimitBackend == "auto" && ResolveRateLimitBackend(cfg) == "memory") {
		add("FLUTICS_RATE_LIMIT_BACKEND=memory is not allowed in production (use postgres or redis)")
	}
	if cfg.Events == "inprocess" {
		add("FLUTICS_EVENTS=inprocess is not allowed in production (use the transactional outbox)")
	}
	if cfg.Telemetry && strings.Contains(cfg.TelemetryURL, "flutics.example") {
		add("FLUTICS_TELEMETRY_URL must not use the example host when telemetry is enabled")
	}

	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("production configuration invalid:\n- %s", strings.Join(problems, "\n- "))
}

func parseHTTPSURL(raw, name string) (*url.URL, error) {
	if raw == "" {
		return nil, fmt.Errorf("%s is required and must be an https URL", name)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%s must be an https URL with a host", name)
	}
	return u, nil
}

func dbSSLModeOK(cfg Config) bool {
	if cfg.DBIAMAuth {
		return true
	}
	pc, err := pgx.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return false
	}
	if pc.TLSConfig != nil {
		return true
	}
	if cfg.DBAllowInsecure {
		if u, err := url.Parse(cfg.DatabaseURL); err == nil {
			if mode := u.Query().Get("sslmode"); mode != "" {
				return strings.EqualFold(mode, "disable")
			}
		}
		if strings.EqualFold(pc.Config.RuntimeParams["sslmode"], "disable") {
			return true
		}
	}
	return false
}
