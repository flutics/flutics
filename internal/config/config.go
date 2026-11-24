// Package config loads server configuration from environment variables.
package config

import (
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env         string // MEADOW_ENV: production enables strict startup checks
	DatabaseURL string
	// MigrateDatabaseURL runs schema migrations (owner role). When empty, DatabaseURL is used.
	MigrateDatabaseURL string
	// BackupDatabaseURL is used for pg_dump (must bypass FORCE RLS). Falls back to AdminDatabaseURL, then DatabaseURL.
	BackupDatabaseURL      string
	AdminDatabaseURL       string
	Addr                   string // platform shell + API
	ContentAddr            string // sandboxed app content origin
	PublicURL              string // e.g. http://localhost:8080
	ContentURL             string // e.g. http://127.0.0.1:8081
	Secret                 string // signs app tokens, encrypts IdP secrets
	PreviousSecret         string // MEADOW_PREVIOUS_SECRET during MEADOW_SECRET rotation
	PreviousSecretTTL      time.Duration
	DataDir                string
	WebDir                 string // built shell (Vite dist)
	ToolchainDir           string // built toolchain (dist-toolchain)
	Storage                string // local | s3 | postgres (default postgres)
	StoragePath            string // local storage root (default DataDir/bundles)
	S3Bucket               string
	S3Region               string
	S3Endpoint             string
	S3AccessKeyID          string
	S3SecretKey            string
	S3PathStyle            bool
	S3Prefix               string
	CORSOrigins            []string
	InsecureCookies        bool
	Seed                   bool
	SeedPassword           string
	WebhookAllow           []string
	EgressAllow            []string // MEADOW_EGRESS_ALLOWLIST; empty does not constrain call_webhook
	WebhookMaxBody         int      // MEADOW_WEBHOOK_MAX_BODY_BYTES, default 5 MiB
	WebhookSigning         string   // default HMAC secret for call_webhook requests
	WebhookSigningPrevious string   // MEADOW_WEBHOOK_SIGNING_SECRET_PREVIOUS overlap
	GitWebhookSecret       string
	OIDCIssuer             string
	OIDCClientID           string
	OIDCClientSecret       string
	Toolchain              string
	DisableRateLimit       bool

	// Database pool and RDS IAM authentication.
	DBMaxConns int32
	DBMinConns int32
	// MaxConnsPerApp caps concurrent app runtime sessions per app (0 = off).
	MaxConnsPerApp int
	// ReservedConns keeps that many connections of the pool for platform
	// traffic, so app sessions never take the whole pool (0 = off).
	ReservedConns      int
	DBIAMAuth          bool   // MEADOW_DB_IAM_AUTH: RDS IAM tokens instead of a password
	DBRegion           string // region for IAM tokens (AWS_REGION)
	DBAllowInsecure    bool   // MEADOW_DB_ALLOW_INSECURE: allow sslmode=disable in production
	BootstrapEmail     string
	BootstrapPassword  string
	BootstrapOrg       string
	BootstrapWorkspace string

	// Shared state across instances.
	RedisURL            string         // REDIS_URL / MEADOW_REDIS_URL: redis://, rediss:// (TLS)
	RateLimitBackend    string         // auto | memory | postgres | redis
	Events              string         // outbox (default) | inprocess
	TrustedProxies      []netip.Prefix // MEADOW_TRUSTED_PROXIES: CIDRs whose X-Forwarded-For is trusted
	InstanceID          string         // MEADOW_INSTANCE_ID; random when empty
	InstanceAdminEmails []string       // MEADOW_INSTANCE_ADMINS comma-separated emails

	// Shutdown: readiness turns 503 for DrainDelay, then in-flight requests get ShutdownTimeout.
	DrainDelay      time.Duration
	ShutdownTimeout time.Duration
	LogLevel        string
	LogFormat       string // text | json (Docker images default json via env)
	Metrics         bool   // MEADOW_METRICS=on
	MetricsToken    string // optional bearer for /metrics

	// Anonymous telemetry (see README "Telemetry").
	Telemetry         bool   // false when MEADOW_TELEMETRY=off or DO_NOT_TRACK=1
	TelemetryOffBy    string // MEADOW_TELEMETRY | DO_NOT_TRACK when switched off by the environment
	TelemetryURL      string
	TelemetryDelay    time.Duration // first send after start-up
	TelemetryInterval time.Duration

	// Container image update check (registry tags) and optional Watchtower apply.
	UpdateCheck      bool
	UpdateCheckOffBy string
	UpdateImage      string
	UpdateInterval   time.Duration
	UpdaterURL       string
	UpdaterToken     string

	// MCPEnabled serves MCP over Streamable HTTP at /mcp (MCP_SERVER_ENABLED, default true).
	MCPEnabled bool
	// AgentResultBytes caps one agent tool result (MEADOW_AGENT_RESULT_BYTES,
	// default 256 KB). AgentPageRows is the default agent page size.
	AgentResultBytes int
	AgentPageRows    int

	// Per-query limits (defaults and instance ceilings; see README).
	DefaultQueryTimeout time.Duration
	DefaultMaxRows      int
	MaxQueryTimeout     time.Duration
	MaxRows             int
	MaxResultBytes      int

	// Per-action transaction limits (statement, lock; see README).
	DefaultActionTimeout      time.Duration
	DefaultTransactionTimeout time.Duration
	MaxActionTimeout          time.Duration
	LockTimeout               time.Duration

	// HTTP server timeouts (both listeners).
	HTTPReadHeaderTimeout time.Duration
	HTTPReadTimeout       time.Duration
	HTTPWriteTimeout      time.Duration
	HTTPIdleTimeout       time.Duration

	// Audit log retention (days); pruned daily by the cluster scheduler.
	AuditRetentionDays int

	// Platform quota defaults (0 = unlimited). See README and meadow.quotas.
	QuotaStorageBytes      int64
	QuotaUploadCount       int64
	QuotaRowsPerTable      int64
	QuotaActionsPerMinute  int64
	QuotaQueriesPerMinute  int64
	QuotaAppsPerWorkspace  int64
	QuotaUsersPerWorkspace int64
	QuotaMCPCallsPerDay    int64

	// HSTS max-age in seconds; 0 disables the header. Production defaults to one year.
	HSTSMaxAge int
	// HSTSMaxAgeInvalid is set when MEADOW_HSTS_MAX_AGE is non-empty but not a valid integer.
	HSTSMaxAgeInvalid bool

	// Cell (FLUTICS_*): multi-tenant cell mode; default off.
	Cell Cell
}

// DefaultTelemetryURL is a placeholder for the telemetry collector (cmd/meadow-cloud);
// set MEADOW_TELEMETRY_URL to the deployed collector.
const DefaultTelemetryURL = "https://telemetry.meadow.example/v1/telemetry/ping"

// DevSecret is the built-in secret for local development only.
const DevSecret = "dev-insecure-secret-change-me-0123456789"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func capBody(n int) int {
	if n <= 0 {
		return 5 << 20
	}
	if n > 32<<20 {
		return 32 << 20
	}
	return n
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

func durEnv(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil && d >= 0 {
		return d
	}
	return def
}

func intEnv(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n > 0 {
		return n
	}
	return def
}

// nonNegEnv reads a count that may legitimately be 0 (0 means disabled).
func nonNegEnv(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

func int64Env(k string, def int64) int64 {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

// ParseCIDRs parses a comma-separated list of CIDRs or single addresses.
// "private" expands to the RFC 1918 + loopback + ULA ranges.
func ParseCIDRs(v string) ([]netip.Prefix, error) {
	out := []netip.Prefix{}
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
			continue
		case p == "private":
			for _, c := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "::1/128", "fc00::/7"} {
				out = append(out, netip.MustParsePrefix(c))
			}
			continue
		case !strings.Contains(p, "/"):
			a, err := netip.ParseAddr(p)
			if err != nil {
				return nil, err
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		pf, err := netip.ParsePrefix(p)
		if err != nil {
			return nil, err
		}
		out = append(out, pf.Masked())
	}
	return out, nil
}

// telemetry reports whether telemetry is on, and which variable turned it off.
func telemetry() (bool, string) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MEADOW_TELEMETRY"))) {
	case "off", "false", "0", "no", "disabled":
		return false, "MEADOW_TELEMETRY"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false, "DO_NOT_TRACK"
	}
	return true, ""
}

func logFormat() string {
	if v := strings.TrimSpace(os.Getenv("MEADOW_LOG_FORMAT")); v != "" {
		return strings.ToLower(v)
	}
	return "text"
}

func metricsOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("MEADOW_METRICS")), "on")
}

func updateCheck() (bool, string) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MEADOW_UPDATE_CHECK"))) {
	case "off", "false", "0", "no", "disabled":
		return false, "MEADOW_UPDATE_CHECK"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false, "DO_NOT_TRACK"
	}
	return true, ""
}

func boolDefault(k string, def bool) bool {
	if b, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(k))); err == nil {
		return b
	}
	return def
}

func boolEnv(k string) bool {
	b, _ := strconv.ParseBool(os.Getenv(k))
	return b
}

// Load reads configuration from the environment with local-dev defaults.
func Load() Config {
	proxies, _ := ParseCIDRs(os.Getenv("MEADOW_TRUSTED_PROXIES"))
	tel, telOff := telemetry()
	upd, updOff := updateCheck()
	updateImage := strings.TrimSpace(os.Getenv("MEADOW_UPDATE_IMAGE"))
	if updateImage == "" {
		upd = false
		if updOff == "" {
			updOff = "MEADOW_UPDATE_IMAGE"
		}
	}
	meadowEnv := strings.ToLower(strings.TrimSpace(env("MEADOW_ENV", "")))
	hsts := 0
	hstsInvalid := false
	if v := strings.TrimSpace(os.Getenv("MEADOW_HSTS_MAX_AGE")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			hstsInvalid = true
		} else {
			hsts = n
		}
	} else if IsProduction(meadowEnv) {
		hsts = 31536000
	}
	cfg := Config{
		Env: meadowEnv,
		DatabaseURL: env("FLUTICS_DATABASE_URL",
			env("MEADOW_DATABASE_URL", env("DATABASE_URL", "postgres://meadow:meadow@localhost:5432/meadow?sslmode=disable"))),
		MigrateDatabaseURL: strings.TrimSpace(env("FLUTICS_DATABASE_MIGRATE_URL",
			env("MEADOW_MIGRATE_DATABASE_URL", ""))),
		BackupDatabaseURL:      strings.TrimSpace(os.Getenv("MEADOW_BACKUP_DATABASE_URL")),
		AdminDatabaseURL:       strings.TrimSpace(os.Getenv("MEADOW_ADMIN_DATABASE_URL")),
		Addr:                   env("MEADOW_ADDR", ":8080"),
		ContentAddr:            env("MEADOW_CONTENT_ADDR", ":8081"),
		PublicURL:              strings.TrimRight(env("MEADOW_PUBLIC_URL", "http://localhost:8080"), "/"),
		ContentURL:             strings.TrimRight(env("MEADOW_CONTENT_URL", "http://127.0.0.1:8081"), "/"),
		Secret:                 env("MEADOW_SECRET", DevSecret),
		PreviousSecret:         strings.TrimSpace(os.Getenv("MEADOW_PREVIOUS_SECRET")),
		PreviousSecretTTL:      durEnv("MEADOW_PREVIOUS_SECRET_TTL", 15*time.Minute),
		DataDir:                env("MEADOW_DATA_DIR", "./data"),
		WebDir:                 env("MEADOW_WEB_DIR", "./web/dist"),
		ToolchainDir:           env("MEADOW_TOOLCHAIN_DIR", "./web/dist-toolchain"),
		Storage:                env("MEADOW_STORAGE", "postgres"),
		StoragePath:            env("MEADOW_STORAGE_PATH", ""),
		S3Bucket:               env("MEADOW_S3_BUCKET", ""),
		S3Region:               env("MEADOW_S3_REGION", env("AWS_REGION", "us-east-1")),
		S3Endpoint:             env("MEADOW_S3_ENDPOINT", ""),
		S3AccessKeyID:          env("MEADOW_S3_ACCESS_KEY_ID", ""),
		S3SecretKey:            env("MEADOW_S3_SECRET_ACCESS_KEY", ""),
		S3PathStyle:            boolEnv("MEADOW_S3_PATH_STYLE"),
		S3Prefix:               env("MEADOW_S3_PREFIX", ""),
		CORSOrigins:            list("MEADOW_CORS_ORIGINS"),
		InsecureCookies:        boolEnv("MEADOW_INSECURE_COOKIES"),
		Seed:                   boolEnv("MEADOW_SEED"),
		SeedPassword:           env("MEADOW_SEED_PASSWORD", "meadow-dev"),
		WebhookAllow:           list("MEADOW_WEBHOOK_ALLOWLIST"),
		EgressAllow:            list("MEADOW_EGRESS_ALLOWLIST"),
		WebhookMaxBody:         capBody(intEnv("MEADOW_WEBHOOK_MAX_BODY_BYTES", 5<<20)),
		WebhookSigning:         env("MEADOW_WEBHOOK_SIGNING_SECRET", ""),
		WebhookSigningPrevious: strings.TrimSpace(os.Getenv("MEADOW_WEBHOOK_SIGNING_SECRET_PREVIOUS")),
		GitWebhookSecret:       env("MEADOW_GIT_WEBHOOK_SECRET", ""),
		OIDCIssuer:             env("MEADOW_OIDC_ISSUER", ""),
		OIDCClientID:           env("MEADOW_OIDC_CLIENT_ID", ""),
		OIDCClientSecret:       env("MEADOW_OIDC_CLIENT_SECRET", ""),
		Toolchain:              env("MEADOW_TOOLCHAIN", "2026.10"),
		DisableRateLimit:       boolEnv("MEADOW_DISABLE_RATE_LIMIT"),

		DBMaxConns:          int32(intEnv("MEADOW_DB_MAX_CONNS", 20)),
		DBMinConns:          int32(intEnv("MEADOW_DB_MIN_CONNS", 0)),
		MaxConnsPerApp:      nonNegEnv("MEADOW_MAX_CONNS_PER_APP", 0),
		ReservedConns:       nonNegEnv("MEADOW_RESERVED_CONNS", 0),
		DBIAMAuth:           boolEnv("MEADOW_DB_IAM_AUTH"),
		DBRegion:            env("MEADOW_DB_REGION", env("AWS_REGION", env("AWS_DEFAULT_REGION", ""))),
		DBAllowInsecure:     boolEnv("MEADOW_DB_ALLOW_INSECURE"),
		BootstrapEmail:      env("MEADOW_BOOTSTRAP_ADMIN_EMAIL", ""),
		BootstrapPassword:   env("MEADOW_BOOTSTRAP_ADMIN_PASSWORD", ""),
		BootstrapOrg:        env("MEADOW_BOOTSTRAP_ORG", ""),
		BootstrapWorkspace:  env("MEADOW_BOOTSTRAP_WORKSPACE", ""),
		RedisURL:            env("MEADOW_REDIS_URL", env("REDIS_URL", "")),
		RateLimitBackend:    strings.ToLower(env("MEADOW_RATE_LIMIT_BACKEND", "auto")),
		Events:              strings.ToLower(env("MEADOW_EVENTS", "outbox")),
		TrustedProxies:      proxies,
		InstanceID:          env("MEADOW_INSTANCE_ID", ""),
		InstanceAdminEmails: list("MEADOW_INSTANCE_ADMINS"),
		DrainDelay:          durEnv("MEADOW_DRAIN_DELAY", 0),
		ShutdownTimeout:     durEnv("MEADOW_SHUTDOWN_TIMEOUT", 25*time.Second),
		LogLevel:            strings.ToLower(env("MEADOW_LOG_LEVEL", "info")),
		LogFormat:           logFormat(),
		Metrics:             metricsOn(),
		MetricsToken:        strings.TrimSpace(os.Getenv("MEADOW_METRICS_TOKEN")),
		Telemetry:           tel,
		TelemetryOffBy:      telOff,
		TelemetryURL:        env("MEADOW_TELEMETRY_URL", DefaultTelemetryURL),
		TelemetryDelay:      durEnv("MEADOW_TELEMETRY_DELAY", 5*time.Minute),
		TelemetryInterval:   durEnv("MEADOW_TELEMETRY_INTERVAL", 24*time.Hour),
		UpdateCheck:         upd,
		UpdateCheckOffBy:    updOff,
		UpdateImage:         updateImage,
		UpdateInterval:      durEnv("MEADOW_UPDATE_INTERVAL", 6*time.Hour),
		UpdaterURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("MEADOW_UPDATER_URL")), "/"),
		UpdaterToken:        strings.TrimSpace(os.Getenv("MEADOW_UPDATER_TOKEN")),
		MCPEnabled:          boolDefault("MCP_SERVER_ENABLED", true),
		AgentResultBytes:    intEnv("MEADOW_AGENT_RESULT_BYTES", 256<<10),
		AgentPageRows:       intEnv("MEADOW_AGENT_PAGE_ROWS", 100),

		DefaultQueryTimeout: durEnv("MEADOW_DEFAULT_QUERY_TIMEOUT", 10*time.Second),
		DefaultMaxRows:      intEnv("MEADOW_DEFAULT_MAX_ROWS", 5000),
		MaxQueryTimeout:     durEnv("MEADOW_MAX_QUERY_TIMEOUT", 30*time.Second),
		MaxRows:             intEnv("MEADOW_MAX_ROWS", 10000),
		MaxResultBytes:      intEnv("MEADOW_MAX_RESULT_BYTES", 10<<20),

		DefaultActionTimeout:      durEnv("MEADOW_DEFAULT_ACTION_TIMEOUT", 5*time.Second),
		DefaultTransactionTimeout: durEnv("MEADOW_DEFAULT_TRANSACTION_TIMEOUT", 15*time.Second),
		MaxActionTimeout:          durEnv("MEADOW_MAX_ACTION_TIMEOUT", 30*time.Second),
		LockTimeout:               durEnv("MEADOW_LOCK_TIMEOUT", 2*time.Second),

		HTTPReadHeaderTimeout: durEnv("MEADOW_HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
		HTTPReadTimeout:       durEnv("MEADOW_HTTP_READ_TIMEOUT", 60*time.Second),
		HTTPWriteTimeout:      durEnv("MEADOW_HTTP_WRITE_TIMEOUT", 10*time.Minute),
		HTTPIdleTimeout:       durEnv("MEADOW_HTTP_IDLE_TIMEOUT", 120*time.Second),
		AuditRetentionDays:    intEnv("MEADOW_AUDIT_RETENTION_DAYS", 365),

		QuotaStorageBytes:      int64Env("MEADOW_QUOTA_STORAGE_BYTES", 0),
		QuotaUploadCount:       int64Env("MEADOW_QUOTA_UPLOAD_COUNT", 0),
		QuotaRowsPerTable:      int64Env("MEADOW_QUOTA_ROWS_PER_TABLE", 0),
		QuotaActionsPerMinute:  int64Env("MEADOW_QUOTA_ACTIONS_PER_MINUTE", 0),
		QuotaQueriesPerMinute:  int64Env("MEADOW_QUOTA_QUERIES_PER_MINUTE", 0),
		QuotaAppsPerWorkspace:  int64Env("MEADOW_QUOTA_APPS_PER_WORKSPACE", 0),
		QuotaUsersPerWorkspace: int64Env("MEADOW_QUOTA_USERS_PER_WORKSPACE", 0),
		QuotaMCPCallsPerDay:    int64Env("MEADOW_QUOTA_MCP_CALLS_PER_DAY", 0),

		HSTSMaxAge:        hsts,
		HSTSMaxAgeInvalid: hstsInvalid,
	}
	cell, err := LoadCell()
	if err == nil {
		cfg.Cell = cell
	}
	return cfg
}
