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
	Env         string // FLUTICS_ENV: production enables strict startup checks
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
	PreviousSecret         string // FLUTICS_PREVIOUS_SECRET during FLUTICS_SECRET rotation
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
	EgressAllow            []string // FLUTICS_EGRESS_ALLOWLIST; empty does not constrain call_webhook
	ConfigEnvAllowlist     []string // FLUTICS_CONFIG_ENV_ALLOWLIST; exact names allowed in config from_env (default none)
	WebhookMaxBody         int      // FLUTICS_WEBHOOK_MAX_BODY_BYTES, default 5 MiB
	WebhookSigning         string   // default HMAC secret for call_webhook requests
	WebhookSigningPrevious string   // FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS overlap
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
	DBIAMAuth          bool   // FLUTICS_DB_IAM_AUTH: RDS IAM tokens instead of a password
	DBRegion           string // region for IAM tokens (AWS_REGION)
	DBAllowInsecure    bool   // FLUTICS_DB_ALLOW_INSECURE: allow sslmode=disable in production
	BootstrapEmail     string
	BootstrapPassword  string
	BootstrapOrg       string
	BootstrapWorkspace string

	// Shared state across instances.
	RedisURL            string         // REDIS_URL / FLUTICS_REDIS_URL: redis://, rediss:// (TLS)
	RateLimitBackend    string         // auto | memory | postgres | redis
	Events              string         // outbox (default) | inprocess
	TrustedProxies      []netip.Prefix // FLUTICS_TRUSTED_PROXIES: CIDRs whose X-Forwarded-For is trusted
	InstanceID          string         // FLUTICS_INSTANCE_ID; random when empty
	InstanceAdminEmails []string       // FLUTICS_INSTANCE_ADMINS comma-separated emails

	// Shutdown: readiness turns 503 for DrainDelay, then in-flight requests get ShutdownTimeout.
	DrainDelay      time.Duration
	ShutdownTimeout time.Duration
	LogLevel        string
	LogFormat       string // text | json (Docker images default json via env)
	Metrics         bool   // FLUTICS_METRICS=on
	MetricsToken    string // optional bearer for /metrics

	// Anonymous telemetry (see README "Telemetry").
	Telemetry         bool   // false when FLUTICS_TELEMETRY=off or DO_NOT_TRACK=1
	TelemetryOffBy    string // FLUTICS_TELEMETRY | DO_NOT_TRACK when switched off by the environment
	TelemetryURL      string
	TelemetryDelay    time.Duration // first send after start-up
	TelemetryInterval time.Duration

	// Container image update check (registry tags) and optional Watchtower apply.
	UpdateCheck      bool
	UpdateCheckOffBy string
	UpdateImage      string
	UpdateInterval   time.Duration
	ReleaseURL       string
	UpdaterURL       string
	UpdaterToken     string

	// MCPEnabled serves MCP over Streamable HTTP at /mcp (MCP_SERVER_ENABLED, default true).
	MCPEnabled bool
	// AgentResultBytes caps one agent tool result (FLUTICS_AGENT_RESULT_BYTES,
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

	// Platform quota defaults (0 = unlimited). See README and flutics.quotas.
	QuotaStorageBytes        int64
	QuotaUploadCount         int64
	QuotaRowsPerTable        int64
	QuotaActionsPerMinute    int64
	QuotaDeliveriesPerMinute int64
	QuotaQueriesPerMinute    int64
	QuotaAppsPerWorkspace    int64
	QuotaUsersPerWorkspace   int64
	QuotaMCPCallsPerDay      int64

	// HSTS max-age in seconds; 0 disables the header. Production defaults to one year.
	HSTSMaxAge int
	// HSTSMaxAgeInvalid is set when FLUTICS_HSTS_MAX_AGE is non-empty but not a valid integer.
	HSTSMaxAgeInvalid bool

	// GrantsV2: off | dual-write | read | write (FLUTICS_GRANTS_V2). Default off.
	GrantsV2 string

	// Cell (FLUTICS_*): multi-tenant cell mode; default off.
	Cell Cell

	// MarketplaceURL is the control-plane catalog origin (FLUTICS_MARKETPLACE_URL).
	MarketplaceURL string
	// MarketplaceAutoUpdateInterval is how often to poll for catalog updates (0 disables).
	MarketplaceAutoUpdateInterval time.Duration
}

// DefaultTelemetryBase is the public telemetry and release feed host.
const DefaultTelemetryBase = "https://telemetry.flutics.com"

// DefaultTelemetryURL is where anonymous daily telemetry is posted.
const DefaultTelemetryURL = DefaultTelemetryBase + "/v1/ping"

// DefaultReleaseURL is where instances read the latest release for update checks.
const DefaultReleaseURL = DefaultTelemetryBase + "/v1/latest"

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
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FLUTICS_TELEMETRY"))) {
	case "off", "false", "0", "no", "disabled":
		return false, "FLUTICS_TELEMETRY"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false, "DO_NOT_TRACK"
	}
	return true, ""
}

func logFormat() string {
	if v := strings.TrimSpace(os.Getenv("FLUTICS_LOG_FORMAT")); v != "" {
		return strings.ToLower(v)
	}
	return "text"
}

func metricsOn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FLUTICS_METRICS")), "on")
}

func updateCheck() (bool, string) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FLUTICS_UPDATE_CHECK"))) {
	case "off", "false", "0", "no", "disabled":
		return false, "FLUTICS_UPDATE_CHECK"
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
	proxies, _ := ParseCIDRs(os.Getenv("FLUTICS_TRUSTED_PROXIES"))
	tel, telOff := telemetry()
	upd, updOff := updateCheck()
	updateImage := strings.TrimSpace(os.Getenv("FLUTICS_UPDATE_IMAGE"))
	if updateImage == "" {
		upd = false
		if updOff == "" {
			updOff = "FLUTICS_UPDATE_IMAGE"
		}
	}
	fluticsEnv := strings.ToLower(strings.TrimSpace(env("FLUTICS_ENV", "")))
	hsts := 0
	hstsInvalid := false
	if v := strings.TrimSpace(os.Getenv("FLUTICS_HSTS_MAX_AGE")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			hstsInvalid = true
		} else {
			hsts = n
		}
	} else if IsProduction(fluticsEnv) {
		hsts = 31536000
	}
	cfg := Config{
		Env: fluticsEnv,
		DatabaseURL: env("FLUTICS_DATABASE_URL",
			env("FLUTICS_DATABASE_URL", env("DATABASE_URL", "postgres://flutics:flutics@localhost:5432/flutics?sslmode=disable"))),
		MigrateDatabaseURL: strings.TrimSpace(env("FLUTICS_DATABASE_MIGRATE_URL",
			env("FLUTICS_MIGRATE_DATABASE_URL", ""))),
		BackupDatabaseURL:      strings.TrimSpace(os.Getenv("FLUTICS_BACKUP_DATABASE_URL")),
		AdminDatabaseURL:       strings.TrimSpace(os.Getenv("FLUTICS_ADMIN_DATABASE_URL")),
		Addr:                   env("FLUTICS_ADDR", ":8080"),
		ContentAddr:            env("FLUTICS_CONTENT_ADDR", ":8081"),
		PublicURL:              strings.TrimRight(env("FLUTICS_PUBLIC_URL", "http://localhost:8080"), "/"),
		ContentURL:             strings.TrimRight(env("FLUTICS_CONTENT_URL", "http://127.0.0.1:8081"), "/"),
		Secret:                 env("FLUTICS_SECRET", DevSecret),
		PreviousSecret:         strings.TrimSpace(os.Getenv("FLUTICS_PREVIOUS_SECRET")),
		PreviousSecretTTL:      durEnv("FLUTICS_PREVIOUS_SECRET_TTL", 15*time.Minute),
		DataDir:                env("FLUTICS_DATA_DIR", "./data"),
		WebDir:                 env("FLUTICS_WEB_DIR", "./web/dist"),
		ToolchainDir:           env("FLUTICS_TOOLCHAIN_DIR", "./web/dist-toolchain"),
		Storage:                env("FLUTICS_STORAGE", "postgres"),
		StoragePath:            env("FLUTICS_STORAGE_PATH", ""),
		S3Bucket:               env("FLUTICS_S3_BUCKET", ""),
		S3Region:               env("FLUTICS_S3_REGION", env("AWS_REGION", "us-east-1")),
		S3Endpoint:             env("FLUTICS_S3_ENDPOINT", ""),
		S3AccessKeyID:          env("FLUTICS_S3_ACCESS_KEY_ID", ""),
		S3SecretKey:            env("FLUTICS_S3_SECRET_ACCESS_KEY", ""),
		S3PathStyle:            boolEnv("FLUTICS_S3_PATH_STYLE"),
		S3Prefix:               env("FLUTICS_S3_PREFIX", ""),
		CORSOrigins:            list("FLUTICS_CORS_ORIGINS"),
		InsecureCookies:        boolEnv("FLUTICS_INSECURE_COOKIES"),
		Seed:                   boolEnv("FLUTICS_SEED"),
		SeedPassword:           env("FLUTICS_SEED_PASSWORD", "flutics-dev"),
		WebhookAllow:           list("FLUTICS_WEBHOOK_ALLOWLIST"),
		EgressAllow:            list("FLUTICS_EGRESS_ALLOWLIST"),
		ConfigEnvAllowlist:     list("FLUTICS_CONFIG_ENV_ALLOWLIST"),
		WebhookMaxBody:         capBody(intEnv("FLUTICS_WEBHOOK_MAX_BODY_BYTES", 5<<20)),
		WebhookSigning:         env("FLUTICS_WEBHOOK_SIGNING_SECRET", ""),
		WebhookSigningPrevious: strings.TrimSpace(os.Getenv("FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS")),
		GitWebhookSecret:       env("FLUTICS_GIT_WEBHOOK_SECRET", ""),
		OIDCIssuer:             env("FLUTICS_OIDC_ISSUER", ""),
		OIDCClientID:           env("FLUTICS_OIDC_CLIENT_ID", ""),
		OIDCClientSecret:       env("FLUTICS_OIDC_CLIENT_SECRET", ""),
		Toolchain:              env("FLUTICS_TOOLCHAIN", "2026.10"),
		DisableRateLimit:       boolEnv("FLUTICS_DISABLE_RATE_LIMIT"),

		DBMaxConns:          int32(intEnv("FLUTICS_DB_MAX_CONNS", 20)),
		DBMinConns:          int32(intEnv("FLUTICS_DB_MIN_CONNS", 0)),
		MaxConnsPerApp:      nonNegEnv("FLUTICS_MAX_CONNS_PER_APP", 0),
		ReservedConns:       nonNegEnv("FLUTICS_RESERVED_CONNS", 0),
		DBIAMAuth:           boolEnv("FLUTICS_DB_IAM_AUTH"),
		DBRegion:            env("FLUTICS_DB_REGION", env("AWS_REGION", env("AWS_DEFAULT_REGION", ""))),
		DBAllowInsecure:     boolEnv("FLUTICS_DB_ALLOW_INSECURE"),
		BootstrapEmail:      env("FLUTICS_BOOTSTRAP_ADMIN_EMAIL", ""),
		BootstrapPassword:   env("FLUTICS_BOOTSTRAP_ADMIN_PASSWORD", ""),
		BootstrapOrg:        env("FLUTICS_BOOTSTRAP_ORG", ""),
		BootstrapWorkspace:  env("FLUTICS_BOOTSTRAP_WORKSPACE", ""),
		RedisURL:            env("FLUTICS_REDIS_URL", env("REDIS_URL", "")),
		RateLimitBackend:    strings.ToLower(env("FLUTICS_RATE_LIMIT_BACKEND", "auto")),
		Events:              strings.ToLower(env("FLUTICS_EVENTS", "outbox")),
		TrustedProxies:      proxies,
		InstanceID:          env("FLUTICS_INSTANCE_ID", ""),
		InstanceAdminEmails: list("FLUTICS_INSTANCE_ADMINS"),
		DrainDelay:          durEnv("FLUTICS_DRAIN_DELAY", 0),
		ShutdownTimeout:     durEnv("FLUTICS_SHUTDOWN_TIMEOUT", 25*time.Second),
		LogLevel:            strings.ToLower(env("FLUTICS_LOG_LEVEL", "info")),
		LogFormat:           logFormat(),
		Metrics:             metricsOn(),
		MetricsToken:        strings.TrimSpace(os.Getenv("FLUTICS_METRICS_TOKEN")),
		Telemetry:           tel,
		TelemetryOffBy:      telOff,
		TelemetryURL:        env("FLUTICS_TELEMETRY_URL", DefaultTelemetryURL),
		ReleaseURL:          strings.TrimRight(strings.TrimSpace(env("FLUTICS_RELEASE_URL", DefaultReleaseURL)), "/"),
		TelemetryDelay:      durEnv("FLUTICS_TELEMETRY_DELAY", 5*time.Minute),
		TelemetryInterval:   durEnv("FLUTICS_TELEMETRY_INTERVAL", 24*time.Hour),
		UpdateCheck:         upd,
		UpdateCheckOffBy:    updOff,
		UpdateImage:         updateImage,
		UpdateInterval:      durEnv("FLUTICS_UPDATE_INTERVAL", 6*time.Hour),
		UpdaterURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("FLUTICS_UPDATER_URL")), "/"),
		UpdaterToken:        strings.TrimSpace(os.Getenv("FLUTICS_UPDATER_TOKEN")),
		MCPEnabled:          boolDefault("MCP_SERVER_ENABLED", true),
		AgentResultBytes:    intEnv("FLUTICS_AGENT_RESULT_BYTES", 256<<10),
		AgentPageRows:       intEnv("FLUTICS_AGENT_PAGE_ROWS", 100),

		DefaultQueryTimeout: durEnv("FLUTICS_DEFAULT_QUERY_TIMEOUT", 10*time.Second),
		DefaultMaxRows:      intEnv("FLUTICS_DEFAULT_MAX_ROWS", 5000),
		MaxQueryTimeout:     durEnv("FLUTICS_MAX_QUERY_TIMEOUT", 30*time.Second),
		MaxRows:             intEnv("FLUTICS_MAX_ROWS", 10000),
		MaxResultBytes:      intEnv("FLUTICS_MAX_RESULT_BYTES", 10<<20),

		DefaultActionTimeout:      durEnv("FLUTICS_DEFAULT_ACTION_TIMEOUT", 5*time.Second),
		DefaultTransactionTimeout: durEnv("FLUTICS_DEFAULT_TRANSACTION_TIMEOUT", 15*time.Second),
		MaxActionTimeout:          durEnv("FLUTICS_MAX_ACTION_TIMEOUT", 30*time.Second),
		LockTimeout:               durEnv("FLUTICS_LOCK_TIMEOUT", 2*time.Second),

		HTTPReadHeaderTimeout: durEnv("FLUTICS_HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
		HTTPReadTimeout:       durEnv("FLUTICS_HTTP_READ_TIMEOUT", 60*time.Second),
		HTTPWriteTimeout:      durEnv("FLUTICS_HTTP_WRITE_TIMEOUT", 10*time.Minute),
		HTTPIdleTimeout:       durEnv("FLUTICS_HTTP_IDLE_TIMEOUT", 120*time.Second),
		AuditRetentionDays:    intEnv("FLUTICS_AUDIT_RETENTION_DAYS", 365),

		QuotaStorageBytes:        int64Env("FLUTICS_QUOTA_STORAGE_BYTES", 0),
		QuotaUploadCount:         int64Env("FLUTICS_QUOTA_UPLOAD_COUNT", 0),
		QuotaRowsPerTable:        int64Env("FLUTICS_QUOTA_ROWS_PER_TABLE", 0),
		QuotaActionsPerMinute:    int64Env("FLUTICS_QUOTA_ACTIONS_PER_MINUTE", 0),
		QuotaDeliveriesPerMinute: int64Env("FLUTICS_QUOTA_DELIVERIES_PER_MINUTE", 0),
		QuotaQueriesPerMinute:    int64Env("FLUTICS_QUOTA_QUERIES_PER_MINUTE", 0),
		QuotaAppsPerWorkspace:    int64Env("FLUTICS_QUOTA_APPS_PER_WORKSPACE", 0),
		QuotaUsersPerWorkspace:   int64Env("FLUTICS_QUOTA_USERS_PER_WORKSPACE", 0),
		QuotaMCPCallsPerDay:      int64Env("FLUTICS_QUOTA_MCP_CALLS_PER_DAY", 0),

		HSTSMaxAge:                    hsts,
		HSTSMaxAgeInvalid:             hstsInvalid,
		GrantsV2:                      ParseGrantsV2(os.Getenv("FLUTICS_GRANTS_V2")),
		MarketplaceURL:                strings.TrimRight(env("FLUTICS_MARKETPLACE_URL", "https://login.flutics.com"), "/"),
		MarketplaceAutoUpdateInterval: durEnv("FLUTICS_MARKETPLACE_AUTO_UPDATE_INTERVAL", time.Hour),
	}
	cell, err := LoadCell()
	if err == nil {
		cfg.Cell = cell
	}
	return cfg
}
