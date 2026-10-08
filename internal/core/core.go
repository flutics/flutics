// Package core implements Meadow's domain logic on top of Postgres: identity,
// workspaces, RBAC administration, app publishing, cross-app data sharing and
// the query/action runtime. HTTP, SCIM, the CLI seed and tests all call into it.
package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/allanbr/meadow/internal/config"
	"github.com/allanbr/meadow/internal/events"
	"github.com/allanbr/meadow/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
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
}

// New creates a service.
func New(db *pgxpool.Pool, st storage.Storage, cfg config.Config) *Service {
	return &Service{DB: db, Store: st, Cfg: cfg, Limiter: NewLimiter(), Usage: &Usage{}}
}

// Error carries an HTTP-ish status and a user-facing message.
type Error struct {
	Status int    `json:"-"`
	Msg    string `json:"error"`
	Detail any    `json:"detail,omitempty"`
}

func (e *Error) Error() string { return e.Msg }

func errf(status int, f string, a ...any) *Error {
	return &Error{Status: status, Msg: fmt.Sprintf(f, a...)}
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

// Audit appends to the audit log. Failures are ignored by design (logged by caller).
func (s *Service) Audit(ctx context.Context, wsID, actorID, actor, action, target string, meta map[string]any) {
	var ws, aid any
	if wsID != "" {
		ws = wsID
	}
	if actorID != "" {
		aid = actorID
	}
	s.DB.Exec(ctx, `insert into meadow.audit_log(workspace_id, actor_id, actor, action, target, meta) values ($1,$2,$3,$4,$5,$6)`,
		ws, aid, actor, action, target, meta)
}

var wsSlugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

var loadedAt sync.Map
