package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxBlobBytes is the largest object stored in flutics.blobs (matches blobs_data_size).
const MaxBlobBytes = 64 << 20

// Postgres stores blobs in the control-plane database (flutics.blobs). It needs
// no disk or bucket, so every instance sharing the database can serve every
// bundle; it suits hosts with an ephemeral filesystem and small deployments.
// Use S3-compatible storage for large volumes of assets.
type Postgres struct{ DB *pgxpool.Pool }

func blobOrgID(ctx context.Context) uuid.UUID {
	id, ok := org.FromContext(ctx)
	if !ok || id == (org.ID{}) {
		id = org.DefaultID
	}
	return uuid.UUID(id)
}

func (p *Postgres) Put(ctx context.Context, key string, data []byte, contentType string) error {
	if len(data) > MaxBlobBytes {
		return fmt.Errorf("blob exceeds maximum size (%d bytes)", MaxBlobBytes)
	}
	oid := blobOrgID(ctx)
	_, err := p.DB.Exec(ctx, `insert into flutics.blobs(key, data, content_type, org_id) values ($1, $2, $3, $4)
		on conflict (key) do update set data = excluded.data, content_type = excluded.content_type, org_id = excluded.org_id, updated_at = now()`,
		key, data, contentType, oid)
	return err
}

func (p *Postgres) Get(ctx context.Context, key string) ([]byte, error) {
	var b []byte
	err := p.DB.QueryRow(ctx, `select data from flutics.blobs where key = $1`, key).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func (p *Postgres) Delete(ctx context.Context, key string) error {
	_, err := p.DB.Exec(ctx, `delete from flutics.blobs where key = $1`, key)
	return err
}

func (p *Postgres) Check(ctx context.Context) error { return probe(ctx, p) }

func (p *Postgres) Describe() string { return "postgres://flutics.blobs" }
