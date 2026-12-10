package config

import (
	"strings"
	"testing"
)

func prodCfg() Config {
	c := Load()
	c.Env = "production"
	c.Secret = strings.Repeat("x", 32)
	c.PublicURL = "https://flutics.example.com"
	c.ContentURL = "https://apps.flutics-content.example.net"
	c.DatabaseURL = "postgres://u:p@db.example.com:5432/flutics?sslmode=require"
	c.Seed = false
	c.InsecureCookies = false
	c.DisableRateLimit = false
	c.LogLevel = "info"
	c.RateLimitBackend = "postgres"
	c.Events = "outbox"
	c.Telemetry = false
	return c
}

func TestValidateProduction_ok(t *testing.T) {
	if err := ValidateProduction(prodCfg()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProduction_previousSecret(t *testing.T) {
	cfg := prodCfg()
	cfg.PreviousSecret = DevSecret
	if err := ValidateProduction(cfg); err == nil {
		t.Fatal("expected invalid previous secret")
	}
	cfg.PreviousSecret = strings.Repeat("y", 32)
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProduction_dbAllowInsecure(t *testing.T) {
	cfg := prodCfg()
	cfg.DBAllowInsecure = true
	cfg.DatabaseURL = "postgres://u:p@db:5432/flutics?sslmode=disable"
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DBAllowInsecure = true
	cfg.DatabaseURL = "postgres://u:p@db.example.com:5432/flutics?sslmode=require"
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProduction_dbTLS(t *testing.T) {
	cfg := prodCfg()
	cfg.DatabaseURL = "postgres://u:p@db.example.com:5432/flutics?sslmode=verify-ca"
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DatabaseURL = "host=db.example.com user=u password=p dbname=flutics sslmode=require"
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DatabaseURL = "postgres://u:p@db.example.com:5432/flutics"
	cfg.DBIAMAuth = true
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProduction_invalid(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"dev secret", func(c *Config) { c.Secret = DevSecret }, "FLUTICS_SECRET"},
		{"short secret", func(c *Config) { c.Secret = "short" }, "FLUTICS_SECRET"},
		{"http public url", func(c *Config) { c.PublicURL = "http://flutics.example.com" }, "FLUTICS_PUBLIC_URL"},
		{"missing content url", func(c *Config) { c.ContentURL = "" }, "FLUTICS_CONTENT_URL"},
		{"same host", func(c *Config) { c.ContentURL = "https://flutics.example.com" }, "same host"},
		{"same registrable domain", func(c *Config) {
			c.PublicURL = "https://app.example.com"
			c.ContentURL = "https://apps.example.com"
		}, "different registrable domain"},
		{"sslmode disable", func(c *Config) { c.DatabaseURL = "postgres://u:p@h/db?sslmode=disable" }, "TLS"},
		{"invalid hsts max age", func(c *Config) { c.HSTSMaxAgeInvalid = true }, "FLUTICS_HSTS_MAX_AGE"},
		{"seed", func(c *Config) { c.Seed = true }, "FLUTICS_SEED"},
		{"insecure cookies", func(c *Config) { c.InsecureCookies = true }, "FLUTICS_INSECURE_COOKIES"},
		{"disable rate limit", func(c *Config) { c.DisableRateLimit = true }, "FLUTICS_DISABLE_RATE_LIMIT"},
		{"debug log", func(c *Config) { c.LogLevel = "debug" }, "FLUTICS_LOG_LEVEL"},
		{"memory limiter", func(c *Config) { c.RateLimitBackend = "memory" }, "FLUTICS_RATE_LIMIT_BACKEND"},
		{"inprocess events", func(c *Config) { c.Events = "inprocess" }, "FLUTICS_EVENTS"},
		{"example telemetry url", func(c *Config) {
			c.Telemetry = true
			c.TelemetryURL = "https://telemetry.flutics.example/v1/ping"
		}, "FLUTICS_TELEMETRY_URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := prodCfg()
			tc.mut(&cfg)
			err := ValidateProduction(cfg)
			if err == nil {
				t.Fatal("expected error")
			}
			msg := err.Error()
			if !strings.Contains(msg, "production configuration invalid") {
				t.Fatalf("message: %q", msg)
			}
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("want substring %q in:\n%s", tc.want, msg)
			}
		})
	}
}

func TestValidateProduction_telemetryDefault(t *testing.T) {
	// The shipped default must pass in production; only an explicit placeholder
	// or internal host is rejected.
	cfg := prodCfg()
	cfg.Telemetry = true
	cfg.TelemetryURL = DefaultTelemetryURL
	if err := ValidateProduction(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateProduction_aggregates(t *testing.T) {
	cfg := prodCfg()
	cfg.Secret = DevSecret
	cfg.Seed = true
	cfg.LogLevel = "debug"
	err := ValidateProduction(cfg)
	if err == nil {
		t.Fatal("expected error")
	}
	n := strings.Count(err.Error(), "\n- ")
	if n < 2 {
		t.Fatalf("expected multiple problems, got:\n%s", err)
	}
}
