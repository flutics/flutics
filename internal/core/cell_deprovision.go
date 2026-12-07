package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5/pgconn"
)

// DeprovisionOrgBySlug permanently removes one tenant org and its data (cell control plane).
// Missing slug is success (idempotent).
func (s *Service) DeprovisionOrgBySlug(ctx context.Context, slug org.Slug) error {
	sys := org.WithSystem(ctx)
	o, err := s.LookupOrgBySlug(sys, slug)
	if err == ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if o.ID == org.DefaultID {
		return errf(409, "cannot deprovision default org")
	}
	if err := s.purgeOrgTenant(sys, o.ID); err != nil {
		return err
	}
	slog.Info("cell org deprovisioned", "org_slug", string(slug), "org_id", o.ID.String())
	return nil
}

func (s *Service) purgeOrgTenant(ctx context.Context, id org.ID) error {
	tables, err := s.orgScopedTables(ctx)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	oid := id.String()
	// Scope the transaction to the org being purged so FORCE RLS policies match its
	// rows even when the server role does not bypass RLS.
	if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, oid); err != nil {
		return err
	}
	const maxPass = 64
	for pass := 0; pass < maxPass; pass++ {
		progress := false
		for _, tbl := range tables {
			tag, err := tx.Exec(ctx, fmt.Sprintf(`delete from flutics.%s where org_id = $1::uuid`, tbl), oid)
			if err != nil {
				var pe *pgconn.PgError
				if errors.As(err, &pe) && pe.Code == "23503" {
					continue
				}
				return fmt.Errorf("purge %s: %w", tbl, err)
			}
			if tag.RowsAffected() > 0 {
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	for _, tbl := range tables {
		var remaining int64
		if err := tx.QueryRow(ctx, fmt.Sprintf(`select count(*) from flutics.%s where org_id = $1::uuid`, tbl), oid).Scan(&remaining); err != nil {
			return err
		}
		if remaining > 0 {
			return fmt.Errorf("purge %s: %d rows remain after passes", tbl, remaining)
		}
	}
	tag, err := tx.Exec(ctx, `delete from flutics.orgs where id = $1::uuid`, oid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

func (s *Service) orgScopedTables(ctx context.Context) ([]string, error) {
	rows, err := s.DB.Query(ctx, `
		select distinct c.table_name
		from information_schema.columns c
		join information_schema.tables t
		  on t.table_schema = c.table_schema and t.table_name = c.table_name
		where c.table_schema = 'flutics'
		  and c.column_name = 'org_id'
		  and t.table_type = 'BASE TABLE'
		  and c.table_name <> 'orgs'
		order by c.table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, name)
	}
	return tables, rows.Err()
}
