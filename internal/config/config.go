// Package config loads server configuration from environment variables.
package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL      string
	Addr             string // platform shell + API
	ContentAddr      string // sandboxed app content origin
	PublicURL        string // e.g. http://localhost:8080
	ContentURL       string // e.g. http://127.0.0.1:8081
	Secret           string // signs app tokens, encrypts IdP secrets
	DataDir          string
	WebDir           string // built shell (Vite dist)
	ToolchainDir     string // built toolchain (dist-toolchain)
	ExamplesDir      string
	Storage          string // local | s3
	S3Bucket         string
	CORSOrigins      []string
	InsecureCookies  bool
	Seed             bool
	SeedPassword     string
	WebhookAllow     []string
	GitWebhookSecret string
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	Toolchain        string
	DisableRateLimit bool
}

// DevSecret is the built-in secret for local development only.
const DevSecret = "dev-insecure-secret-change-me-0123456789"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func list(k string) []string {
	out := []string{}
	for _, p := range strings.Split(os.Getenv(k), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func boolEnv(k string) bool {
	b, _ := strconv.ParseBool(os.Getenv(k))
	return b
}

// Load reads configuration from the environment with local-dev defaults.
func Load() Config {
	return Config{
		DatabaseURL:      env("MEADOW_DATABASE_URL", "postgres://meadow:meadow@localhost:5432/meadow?sslmode=disable"),
		Addr:             env("MEADOW_ADDR", ":8080"),
		ContentAddr:      env("MEADOW_CONTENT_ADDR", ":8081"),
		PublicURL:        strings.TrimRight(env("MEADOW_PUBLIC_URL", "http://localhost:8080"), "/"),
		ContentURL:       strings.TrimRight(env("MEADOW_CONTENT_URL", "http://127.0.0.1:8081"), "/"),
		Secret:           env("MEADOW_SECRET", DevSecret),
		DataDir:          env("MEADOW_DATA_DIR", "./data"),
		WebDir:           env("MEADOW_WEB_DIR", "./web/dist"),
		ToolchainDir:     env("MEADOW_TOOLCHAIN_DIR", "./web/dist-toolchain"),
		ExamplesDir:      env("MEADOW_EXAMPLES_DIR", "./examples"),
		Storage:          env("MEADOW_STORAGE", "local"),
		S3Bucket:         env("MEADOW_S3_BUCKET", ""),
		CORSOrigins:      list("MEADOW_CORS_ORIGINS"),
		InsecureCookies:  boolEnv("MEADOW_INSECURE_COOKIES"),
		Seed:             boolEnv("MEADOW_SEED"),
		SeedPassword:     env("MEADOW_SEED_PASSWORD", "meadow-dev"),
		WebhookAllow:     list("MEADOW_WEBHOOK_ALLOWLIST"),
		GitWebhookSecret: env("MEADOW_GIT_WEBHOOK_SECRET", ""),
		OIDCIssuer:       env("MEADOW_OIDC_ISSUER", ""),
		OIDCClientID:     env("MEADOW_OIDC_CLIENT_ID", ""),
		OIDCClientSecret: env("MEADOW_OIDC_CLIENT_SECRET", ""),
		Toolchain:        env("MEADOW_TOOLCHAIN", "2026.10"),
		DisableRateLimit: boolEnv("MEADOW_DISABLE_RATE_LIMIT"),
	}
}
