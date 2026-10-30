package vault

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/auth"
)

// ErrNotFound is returned when a secret does not exist in the given scope.
var ErrNotFound = errors.New("secret not found")

// ErrNoMetaUpdate is returned when PATCH has no metadata fields.
var ErrNoMetaUpdate = errors.New("no metadata fields to update")

// Scope identifies where a secret lives.
type Scope struct {
	Kind        string // instance | workspace | user
	WorkspaceID string
	UserID      string
}

// Meta is secret metadata (never includes the value).
type Meta struct {
	ID          string
	Name        string
	Kind        string
	Description string
	Scope       Scope
	Version     int
	ByteLen     int
	AppsMayUse  bool
	CreatedBy   string
	UpdatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastUsedAt  *time.Time
}

// PutInput upserts a secret.
type PutInput struct {
	Kind        string
	Description string
	AppsMayUse  *bool
	Value       []byte // nil = metadata-only update
	ActorID     string
}

// MetaPatchInput updates metadata only (pointer = field present; nil *string clears description).
type MetaPatchInput struct {
	Kind        *string
	Description *string
	AppsMayUse  *bool
	ActorID     string
}

// Backend stores sealed secrets.
type Backend interface {
	Put(ctx context.Context, s Scope, name string, in PutInput) (Meta, error)
	UpdateMeta(ctx context.Context, s Scope, name string, in MetaPatchInput) (Meta, error)
	Get(ctx context.Context, s Scope, name string) ([]byte, Meta, error)
	Delete(ctx context.Context, s Scope, name string) error
	List(ctx context.Context, s Scope) ([]Meta, error)
}

// Resealer re-encrypts vault rows under a new key.
type Resealer interface {
	Reseal(ctx context.Context, tx pgx.Tx, ring auth.KeyRing) (int, error)
}
