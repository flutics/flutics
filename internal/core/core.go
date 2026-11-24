// Package core implements Meadow's domain logic on top of Postgres: identity,
// workspaces, RBAC administration, app publishing, cross-app data sharing and
// the query/action runtime. HTTP, SCIM, the CLI seed and tests all call into it.
package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/metering"
	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/storage"
	"github.com/meadow-platform/meadow/internal/vault"
)

// Service bundles dependencies for domain operations.
type Service struct {
	DB      *pgxpool.Pool
	Store   storage.Storage
	Cfg     config.Config
	Limiter *Limiter
	Bus     *events.Bus // nil disables events (some tests)
	Usage   *Usage      // query/action counters for telemetry
	rtCache sync.Map    // version id -> *appRuntime

	sfExec           snowflake.Executor
	emailTestSender  email.Sender // test seam; nil uses SMTP with the egress dialer
	SnowflakeBaseURL func(account string) string
	sfLim            *sfConnLimiter
	appLim           *appPool
	sfOAuthTokens    snowflake.AccessTokenCache

	auditCh chan auditEventRow // async audit writer (nil in some tests)

	Vault *vault.PG
	Meter *metering.Runner

	startedAt time.Time
}

// New creates a service.
func New(db *pgxpool.Pool, st storage.Storage, cfg config.Config) *Service {
	s := &Service{DB: db, Store: st, Cfg: cfg, Limiter: NewLimiter(), Usage: &Usage{}, startedAt: time.Now()}
	s.sfLim = &sfConnLimiter{m: make(map[string]*sfSem)}
	poolMax := 0
	if db != nil {
		poolMax = int(db.Config().MaxConns)
	}
	s.appLim = newAppPool(cfg.MaxConnsPerApp, cfg.ReservedConns, poolMax, 0)
	s.Vault = &vault.PG{DB: db, Ring: func() auth.KeyRing { return s.Ring() }}
	s.Meter = metering.New(db, cfg.Cell.Mode)
	return s
}

// Error carries an HTTP-ish status and a user-facing message.
type Error struct {
	Status     int    `json:"-"`
	Code       string `json:"-"`
	OAuthCode  string `json:"-"` // RFC 6749/7591 error code for OAuth endpoints
	Msg        string `json:"-"`
	Detail     any    `json:"detail,omitempty"`
	RetryAfter int    `json:"-"` // seconds; sent as Retry-After on 429
}

func (e *Error) Error() string { return e.Msg }

func errf(status int, f string, a ...any) *Error {
	return &Error{Status: status, Code: codeForStatus(status), Msg: fmt.Sprintf(f, a...)}
}

// Common errors.
var (
	ErrNotFound  = &Error{Status: 404, Msg: "not found"}
	ErrForbidden = &Error{Status: 403, Msg: "forbidden"}
)

// AsError extracts a *Error.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

var slugClean = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns a display name into a slug.
func Slugify(s string) string {
	s = slugClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	return strings.Trim(s, "-")
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

var wsSlugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

// ValidWorkspaceSlug reports whether slug satisfies workspace slug rules.
func ValidWorkspaceSlug(slug string) bool {
	return wsSlugRe.MatchString(slug)
}

var loadedAt sync.Map
