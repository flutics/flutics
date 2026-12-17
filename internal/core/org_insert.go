package core

import (
	"context"
	"errors"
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

// OrgUUID is the tenant org for instance-level settings (see orgUUID).
func (s *Service) OrgUUID(ctx context.Context) (uuid.UUID, error) {
	return s.orgUUID(ctx)
}

// publishWriteOrg is the tenant for publish inserts. CLI and PAT publish often
// lack a request org on the context; resolve it from the target workspace.
func (s *Service) publishWriteOrg(ctx context.Context, workspaceID string) (uuid.UUID, error) {
	if oid, err := s.orgUUID(ctx); err == nil {
		return oid, nil
	} else if !s.Cfg.Cell.Mode || !errors.Is(err, org.ErrNoOrg) {
		return uuid.UUID{}, err
	}
	var oid uuid.UUID
	err := s.DB.QueryRow(org.WithSystem(ctx), `select org_id from flutics.workspaces where id = $1`, workspaceID).Scan(&oid)
	if noRows(err) {
		return uuid.UUID{}, errf(404, "workspace not found")
	}
	if err != nil {
		return uuid.UUID{}, err
	}
	return oid, nil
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
