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
}

// DefaultTelemetryURL is a placeholder for the telemetry collector (cmd/meadow-cloud);
// set MEADOW_TELEMETRY_URL to the deployed collector.
const DefaultTelemetryURL = "https://telemetry.meadow.example/v1/telemetry/ping"

// DevSecret is the built-in secret for local development only.
const DevSecret = "dev-insecure-secret-change-me-0123456789"

func envKey(name, def string) string {
	return Env(name, def)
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

func listKey(name string) []string {
	out := []string{}
	for _, p := range strings.Split(getenv(name), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func durEnvKey(name string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(getenv(name)); err == nil && d >= 0 {
		return d
	}
	return def
}

func intEnvKey(name string, def int) int {
	if n, err := strconv.Atoi(getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

// nonNegEnv reads a count that may legitimately be 0 (0 means disabled).
func nonNegEnvKey(name string, def int) int {
	if v := getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

func int64EnvKey(name string, def int64) int64 {
	if v := getenv(name); v != "" {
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
	switch strings.ToLower(getenv("TELEMETRY")) {
	case "off", "false", "0", "no", "disabled":
		if _, ok := LookupEnv("TELEMETRY"); ok {
			return false, "FLUTICS_TELEMETRY"
		}
		return false, "MEADOW_TELEMETRY"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false, "DO_NOT_TRACK"
	}
	return true, ""
}

func logFormat() string {
	if v := getenv("LOG_FORMAT"); v != "" {
		return strings.ToLower(v)
	}
	return "text"
}

func metricsOn() bool {
	return strings.EqualFold(getenv("METRICS"), "on")
}

func updateCheck() (bool, string) {
	switch strings.ToLower(getenv("UPDATE_CHECK")) {
	case "off", "false", "0", "no", "disabled":
		return false, "MEADOW_UPDATE_CHECK"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))) {
	case "1", "true", "yes":
		return false, "DO_NOT_TRACK"
	}
	return true, ""
}

func boolDefaultKey(name string, def bool) bool {
	if v := getenv(name); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func boolEnvKey(name string) bool {
	b, _ := strconv.ParseBool(getenv(name))
	return b
}

// Load reads configuration from the environment with local-dev defaults.
func Load() Config {
	proxies, _ := ParseCIDRs(getenv("TRUSTED_PROXIES"))
	tel, telOff := telemetry()
	upd, updOff := updateCheck()
	updateImage := getenv("UPDATE_IMAGE")
	if updateImage == "" {
		upd = false
		if updOff == "" {
			updOff = "MEADOW_UPDATE_IMAGE"
		}
	}
	meadowEnv := strings.ToLower(envKey("ENV", ""))
	hsts := 0
	hstsInvalid := false
	if v := getenv("HSTS_MAX_AGE"); v != "" {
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
		Env:                    meadowEnv,
		DatabaseURL:            envKey("DATABASE_URL", EnvPlain("DATABASE_URL", "postgres://meadow:meadow@localhost:5432/meadow?sslmode=disable")),
		BackupDatabaseURL:      getenv("BACKUP_DATABASE_URL"),
		AdminDatabaseURL:       getenv("ADMIN_DATABASE_URL"),
		Addr:                   envKey("ADDR", ":8080"),
		ContentAddr:            envKey("CONTENT_ADDR", ":8081"),
		PublicURL:              strings.TrimRight(envKey("PUBLIC_URL", "http://localhost:8080"), "/"),
		ContentURL:             strings.TrimRight(envKey("CONTENT_URL", "http://127.0.0.1:8081"), "/"),
		Secret:                 envKey("SECRET", DevSecret),
		PreviousSecret:         getenv("PREVIOUS_SECRET"),
		PreviousSecretTTL:      durEnvKey("PREVIOUS_SECRET_TTL", 15*time.Minute),
		DataDir:                envKey("DATA_DIR", "./data"),
		WebDir:                 envKey("WEB_DIR", "./web/dist"),
		ToolchainDir:           envKey("TOOLCHAIN_DIR", "./web/dist-toolchain"),
		Storage:                envKey("STORAGE", "postgres"),
		StoragePath:            envKey("STORAGE_PATH", ""),
		S3Bucket:               envKey("S3_BUCKET", ""),
		S3Region:               envKey("S3_REGION", EnvPlain("AWS_REGION", "us-east-1")),
		S3Endpoint:             envKey("S3_ENDPOINT", ""),
		S3AccessKeyID:          envKey("S3_ACCESS_KEY_ID", ""),
		S3SecretKey:            envKey("S3_SECRET_ACCESS_KEY", ""),
		S3PathStyle:            boolEnvKey("S3_PATH_STYLE"),
		S3Prefix:               envKey("S3_PREFIX", ""),
		CORSOrigins:            listKey("CORS_ORIGINS"),
		InsecureCookies:        boolEnvKey("INSECURE_COOKIES"),
		Seed:                   boolEnvKey("SEED"),
		SeedPassword:           envKey("SEED_PASSWORD", "meadow-dev"),
		WebhookAllow:           listKey("WEBHOOK_ALLOWLIST"),
		EgressAllow:            listKey("EGRESS_ALLOWLIST"),
		WebhookMaxBody:         capBody(intEnvKey("WEBHOOK_MAX_BODY_BYTES", 5<<20)),
		WebhookSigning:         envKey("WEBHOOK_SIGNING_SECRET", ""),
		WebhookSigningPrevious: getenv("WEBHOOK_SIGNING_SECRET_PREVIOUS"),
		GitWebhookSecret:       envKey("GIT_WEBHOOK_SECRET", ""),
		OIDCIssuer:             envKey("OIDC_ISSUER", ""),
		OIDCClientID:           envKey("OIDC_CLIENT_ID", ""),
		OIDCClientSecret:       envKey("OIDC_CLIENT_SECRET", ""),
		Toolchain:              envKey("TOOLCHAIN", "2026.10"),
		DisableRateLimit:       boolEnvKey("DISABLE_RATE_LIMIT"),

		DBMaxConns:          int32(intEnvKey("DB_MAX_CONNS", 20)),
		DBMinConns:          int32(intEnvKey("DB_MIN_CONNS", 0)),
		MaxConnsPerApp:      nonNegEnvKey("MAX_CONNS_PER_APP", 0),
		ReservedConns:       nonNegEnvKey("RESERVED_CONNS", 0),
		DBIAMAuth:           boolEnvKey("DB_IAM_AUTH"),
		DBRegion:            envKey("DB_REGION", EnvPlain("AWS_REGION", EnvPlain("AWS_DEFAULT_REGION", ""))),
		DBAllowInsecure:     boolEnvKey("DB_ALLOW_INSECURE"),
		BootstrapEmail:      envKey("BOOTSTRAP_ADMIN_EMAIL", ""),
		BootstrapPassword:   envKey("BOOTSTRAP_ADMIN_PASSWORD", ""),
		BootstrapOrg:        envKey("BOOTSTRAP_ORG", ""),
		BootstrapWorkspace:  envKey("BOOTSTRAP_WORKSPACE", ""),
		RedisURL:            envKey("REDIS_URL", EnvPlain("REDIS_URL", "")),
		RateLimitBackend:    strings.ToLower(envKey("RATE_LIMIT_BACKEND", "auto")),
		Events:              strings.ToLower(envKey("EVENTS", "outbox")),
		TrustedProxies:      proxies,
		InstanceID:          envKey("INSTANCE_ID", ""),
		InstanceAdminEmails: listKey("INSTANCE_ADMINS"),
		DrainDelay:          durEnvKey("DRAIN_DELAY", 0),
		ShutdownTimeout:     durEnvKey("SHUTDOWN_TIMEOUT", 25*time.Second),
		LogLevel:            strings.ToLower(envKey("LOG_LEVEL", "info")),
		LogFormat:           logFormat(),
		Metrics:             metricsOn(),
		MetricsToken:        getenv("METRICS_TOKEN"),
		Telemetry:           tel,
		TelemetryOffBy:      telOff,
		TelemetryURL:        envKey("TELEMETRY_URL", DefaultTelemetryURL),
		TelemetryDelay:      durEnvKey("TELEMETRY_DELAY", 5*time.Minute),
		TelemetryInterval:   durEnvKey("TELEMETRY_INTERVAL", 24*time.Hour),
		UpdateCheck:         upd,
		UpdateCheckOffBy:    updOff,
		UpdateImage:         updateImage,
		UpdateInterval:      durEnvKey("UPDATE_INTERVAL", 6*time.Hour),
		UpdaterURL:          strings.TrimRight(getenv("UPDATER_URL"), "/"),
		UpdaterToken:        getenv("UPDATER_TOKEN"),
		MCPEnabled: func() bool {
			if v := strings.TrimSpace(os.Getenv("MCP_SERVER_ENABLED")); v != "" {
				b, err := strconv.ParseBool(v)
				if err == nil {
					return b
				}
			}
			return true
		}(),
		AgentResultBytes:    intEnvKey("AGENT_RESULT_BYTES", 256<<10),
		AgentPageRows:       intEnvKey("AGENT_PAGE_ROWS", 100),

		DefaultQueryTimeout: durEnvKey("DEFAULT_QUERY_TIMEOUT", 10*time.Second),
		DefaultMaxRows:      intEnvKey("DEFAULT_MAX_ROWS", 5000),
		MaxQueryTimeout:     durEnvKey("MAX_QUERY_TIMEOUT", 30*time.Second),
		MaxRows:             intEnvKey("MAX_ROWS", 10000),
		MaxResultBytes:      intEnvKey("MAX_RESULT_BYTES", 10<<20),

		DefaultActionTimeout:      durEnvKey("DEFAULT_ACTION_TIMEOUT", 5*time.Second),
		DefaultTransactionTimeout: durEnvKey("DEFAULT_TRANSACTION_TIMEOUT", 15*time.Second),
		MaxActionTimeout:          durEnvKey("MAX_ACTION_TIMEOUT", 30*time.Second),
		LockTimeout:               durEnvKey("LOCK_TIMEOUT", 2*time.Second),

		HTTPReadHeaderTimeout: durEnvKey("HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
		HTTPReadTimeout:       durEnvKey("HTTP_READ_TIMEOUT", 60*time.Second),
		HTTPWriteTimeout:      durEnvKey("HTTP_WRITE_TIMEOUT", 10*time.Minute),
		HTTPIdleTimeout:       durEnvKey("HTTP_IDLE_TIMEOUT", 120*time.Second),
		AuditRetentionDays:    intEnvKey("AUDIT_RETENTION_DAYS", 365),

		QuotaStorageBytes:      int64EnvKey("QUOTA_STORAGE_BYTES", 0),
		QuotaUploadCount:       int64EnvKey("QUOTA_UPLOAD_COUNT", 0),
		QuotaRowsPerTable:      int64EnvKey("QUOTA_ROWS_PER_TABLE", 0),
		QuotaActionsPerMinute:  int64EnvKey("QUOTA_ACTIONS_PER_MINUTE", 0),
		QuotaQueriesPerMinute:  int64EnvKey("QUOTA_QUERIES_PER_MINUTE", 0),
		QuotaAppsPerWorkspace:  int64EnvKey("QUOTA_APPS_PER_WORKSPACE", 0),
		QuotaUsersPerWorkspace: int64EnvKey("QUOTA_USERS_PER_WORKSPACE", 0),
		QuotaMCPCallsPerDay:    int64EnvKey("QUOTA_MCP_CALLS_PER_DAY", 0),

		HSTSMaxAge:        hsts,
		HSTSMaxAgeInvalid: hstsInvalid,
	}
	LogRenameDeprecation()
	return cfg
}
