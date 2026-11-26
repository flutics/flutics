package core

import (
	"context"
	"fmt"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// orgUUID returns the tenant org every org-scoped INSERT must set. System/boot
// paths use org.WithSystem and fall back to DefaultID when cell mode is off.
func (s *Service) orgUUID(ctx context.Context) (uuid.UUID, error) {
	return org.InsertUUID(ctx, s.Cfg.Cell.Mode)
}

func putBlobTx(ctx context.Context, tx pgx.Tx, oid uuid.UUID, key string, data []byte, contentType string) error {
	if len(data) > storage.MaxBlobBytes {
		return fmt.Errorf("blob exceeds maximum size (%d bytes)", storage.MaxBlobBytes)
	}
	_, err := tx.Exec(ctx, `insert into flutics.blobs(key, data, content_type, org_id) values ($1, $2, $3, $4)
		on conflict (key) do update set data = excluded.data, content_type = excluded.content_type, org_id = excluded.org_id, updated_at = now()`,
		key, data, contentType, oid)
	return err
}
