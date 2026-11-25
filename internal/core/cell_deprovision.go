package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/flutics/flutics/internal/org"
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
		return err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	oid := id.String()
	for _, tbl := range tables {
		q := fmt.Sprintf(`delete from flutics.%s where org_id = $1::uuid`, tbl)
		if _, err := s.DB.Exec(ctx, q, oid); err != nil {
			return fmt.Errorf("purge %s: %w", tbl, err)
		}
	}
	tag, err := s.DB.Exec(ctx, `delete from flutics.orgs where id = $1::uuid`, oid)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
