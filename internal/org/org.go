// Package org defines cell org identity and slug rules (cell contract v1).
package org

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ID is an OrgID (uuid).
type ID uuid.UUID

// DefaultID is the self-host default org (single-tenant installs).
var DefaultID = ID(uuid.MustParse("00000000-0000-0000-0000-000000000001"))

// Slug is an OrgSlug.
type Slug string

// Status is active or suspended.
type Status string

const (
	StatusActive    Status = "active"
	StatusSuspended Status = "suspended"
)

// Org is a tenant on a cell.
type Org struct {
	ID        ID        `json:"id"`
	Slug      Slug      `json:"slug"`
	Name      string    `json:"name"`
	Status    Status    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)

var reserved = map[string]struct{}{
	"www": {}, "login": {}, "docs": {}, "demo": {}, "app": {}, "api": {}, "mcp": {},
}

var ErrReservedSlug = errors.New("reserved org slug")

// ParseSlug validates and returns an OrgSlug.
func ParseSlug(s string) (Slug, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if !slugRe.MatchString(s) {
		return "", fmt.Errorf("invalid org slug")
	}
	if _, ok := reserved[s]; ok {
		return "", ErrReservedSlug
	}
	return Slug(s), nil
}

func (id ID) String() string { return uuid.UUID(id).String() }

func (id ID) UUID() uuid.UUID { return uuid.UUID(id) }

func ParseID(s string) (ID, error) {
	u, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return ID{}, err
	}
	return ID(u), nil
}

type ctxKey struct{}

// WithContext stores the resolved org ID for this request (pool acquire reads it).
func WithContext(ctx context.Context, id ID) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// FromContext returns the org ID set by middleware, if any.
func FromContext(ctx context.Context) (ID, bool) {
	v := ctx.Value(ctxKey{})
	if v == nil {
		return ID{}, false
	}
	id, ok := v.(ID)
	return id, ok
}

// FromContextOrDefault returns the context org or DefaultID when cell mode is off.
func FromContextOrDefault(ctx context.Context, cellMode bool) ID {
	if id, ok := FromContext(ctx); ok {
		return id
	}
	if cellMode {
		return ID{}
	}
	return DefaultID
}

// ErrNoOrg is returned when a write requires a tenant org that is not on the context.
var ErrNoOrg = errors.New("missing org in context")

// InsertUUID returns the org_id value for org-scoped INSERT columns. Cell mode
// requires a resolved request org; single-tenant installs may fall back to DefaultID.
func InsertUUID(ctx context.Context, cellMode bool) (uuid.UUID, error) {
	// An explicit org wins over the system flag, as it does when the pool sets
	// flutics.org_id, so inserts land in the org the connection is scoped to.
	if id, ok := FromContext(ctx); ok && id != (ID{}) {
		return uuid.UUID(id), nil
	}
	if System(ctx) {
		return uuid.UUID(DefaultID), nil
	}
	if cellMode {
		return uuid.UUID{}, ErrNoOrg
	}
	return uuid.UUID(DefaultID), nil
}

type systemKey struct{}

// WithSystem marks boot, migrations, cell-admin and meter flush paths that may
// use the pool without a resolved request org.
func WithSystem(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemKey{}, true)
}

// System reports whether the pool may acquire without flutics.org_id (cell mode).
func System(ctx context.Context) bool {
	v := ctx.Value(systemKey{})
	b, _ := v.(bool)
	return b
}
