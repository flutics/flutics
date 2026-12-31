package orgdek

import (
	"context"
	"errors"
	"time"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Record is one wrapped org DEK row.
type Record struct {
	OrgID     org.ID
	KeyID     uuid.UUID
	Wrapped   []byte
	CreatedAt time.Time
	RetiredAt *time.Time
}

// Store persists wrapped org DEKs.
type Store struct {
	DB  *pgxpool.Pool
	KEK KEK
}

func (s *Store) Current(ctx context.Context, oid org.ID) (Record, [32]byte, error) {
	var zero [32]byte
	var rec Record
	var keyID uuid.UUID
	var wrapped []byte
	var retired *time.Time
	err := s.DB.QueryRow(ctx, `select key_id, wrapped_dek, created_at, retired_at
		from flutics.org_deks where org_id = $1::uuid and retired_at is null`, oid.String()).
		Scan(&keyID, &wrapped, &rec.CreatedAt, &retired)
	if err == pgx.ErrNoRows {
		return Record{}, zero, err
	}
	if err != nil {
		return Record{}, zero, err
	}
	rec.OrgID = oid
	rec.KeyID = keyID
	rec.Wrapped = wrapped
	rec.RetiredAt = retired
	dek, err := UnwrapDEK(s.KEK, wrapped)
	if err != nil {
		return Record{}, zero, err
	}
	return rec, dek, nil
}

// ByKeyID returns the org's DEK, current or retired, whose 32-bit id (the one in a
// sealed blob header) is kid, so blobs sealed before a rotation stay readable.
func (s *Store) ByKeyID(ctx context.Context, oid org.ID, kid uint32) ([32]byte, error) {
	var zero [32]byte
	rows, err := s.DB.Query(ctx, `select key_id, wrapped_dek from flutics.org_deks where org_id = $1::uuid`, oid.String())
	if err != nil {
		return zero, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var wrapped []byte
		if err := rows.Scan(&id, &wrapped); err != nil {
			return zero, err
		}
		if KeyIDUint32(id) == kid {
			return UnwrapDEK(s.KEK, wrapped)
		}
	}
	if err := rows.Err(); err != nil {
		return zero, err
	}
	return zero, pgx.ErrNoRows
}

// Ensure inserts a current DEK for the org when missing.
func (s *Store) Ensure(ctx context.Context, oid org.ID) (uuid.UUID, error) {
	ctx = org.WithContext(ctx, oid)
	_, _, err := s.Current(ctx, oid)
	if err == nil {
		return uuid.Nil, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	var dek [32]byte
	if _, err := randomRead(dek[:]); err != nil {
		return uuid.Nil, err
	}
	wrapped, err := WrapDEK(s.KEK.Current, dek)
	if err != nil {
		return uuid.Nil, err
	}
	keyID := uuid.New()
	_, err = s.DB.Exec(ctx, `insert into flutics.org_deks (org_id, key_id, wrapped_dek) values ($1::uuid, $2::uuid, $3)`,
		oid.String(), keyID.String(), wrapped)
	if err != nil {
		return uuid.Nil, err
	}
	return keyID, nil
}

// InsertRotation mints a new current DEK and retires the prior row.
func (s *Store) InsertRotation(ctx context.Context, oid org.ID) (uuid.UUID, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback(ctx)
	// System-context connections have no flutics.org_id; scope this tx to the org so FORCE RLS applies to its rows.
	if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, oid.String()); err != nil {
		return uuid.Nil, err
	}
	var oldID uuid.UUID
	hasOld := true
	err = tx.QueryRow(ctx, `select key_id from flutics.org_deks where org_id = $1::uuid and retired_at is null for update`,
		oid.String()).Scan(&oldID)
	if errors.Is(err, pgx.ErrNoRows) {
		hasOld = false
		err = nil
	} else if err != nil {
		return uuid.Nil, err
	}
	var dek [32]byte
	if _, err := randomRead(dek[:]); err != nil {
		return uuid.Nil, err
	}
	wrapped, err := WrapDEK(s.KEK.Current, dek)
	if err != nil {
		return uuid.Nil, err
	}
	keyID := uuid.New()
	if hasOld {
		if _, err := tx.Exec(ctx, `update flutics.org_deks set retired_at = now() where key_id = $1::uuid`, oldID.String()); err != nil {
			return uuid.Nil, err
		}
	}
	if _, err := tx.Exec(ctx, `insert into flutics.org_deks (org_id, key_id, wrapped_dek) values ($1::uuid, $2::uuid, $3)`,
		oid.String(), keyID.String(), wrapped); err != nil {
		return uuid.Nil, err
	}
	return keyID, tx.Commit(ctx)
}

// ListWrapped returns all non-retired wrapped DEKs (for KEK rewrap).
func (s *Store) ListWrapped(ctx context.Context) ([]Record, error) {
	rows, err := s.DB.Query(ctx, `select org_id, key_id, wrapped_dek, created_at, retired_at
		from flutics.org_deks where retired_at is null order by org_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		var rec Record
		var oid, keyID uuid.UUID
		var retired *time.Time
		if err := rows.Scan(&oid, &keyID, &rec.Wrapped, &rec.CreatedAt, &retired); err != nil {
			return nil, err
		}
		rec.OrgID = org.ID(oid)
		rec.KeyID = keyID
		rec.RetiredAt = retired
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpdateWrapped replaces the wrapped blob for key_id (KEK rewrap).
func (s *Store) UpdateWrapped(ctx context.Context, keyID uuid.UUID, wrapped []byte) error {
	tag, err := s.DB.Exec(ctx, `update flutics.org_deks set wrapped_dek = $2 where key_id = $1::uuid`, keyID.String(), wrapped)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
