package core

import (
	"context"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

// BackfillOrgDEKs creates DEKs and re-seals org secret columns under each org DEK (idempotent).
func (s *Service) BackfillOrgDEKs(ctx context.Context) (int, error) {
	if !s.orgDEKEnabled() {
		return 0, nil
	}
	sys := org.WithSystem(ctx)
	rows, err := s.DB.Query(sys, `select id from flutics.orgs`)
	if err != nil {
		return 0, err
	}
	var ids []org.ID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, org.ID(id))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, oid := range ids {
		octx := org.WithContext(sys, oid)
		if err := s.EnsureOrgDEK(octx, oid); err != nil {
			return n, err
		}
		if _, err := s.resealOrgSecrets(octx, oid); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Service) resealOrgSecrets(ctx context.Context, oid org.ID) (int, error) {
	octx := org.WithContext(ctx, oid)
	total := 0
	tables := []struct {
		table, col, idCol string
	}{
		{"instance_settings", "secrets_enc", "key"},
		{"idp_configs", "client_secret_enc", "workspace_id"},
		{"connections", "oauth_client_secret_enc", "id"},
		{"directory_syncs", "credentials_enc", "workspace_id"},
	}
	for _, t := range tables {
		rows, err := s.DB.Query(octx, `select `+t.idCol+`, `+t.col+` from flutics.`+t.table+`
			where org_id = $1::uuid and `+t.col+` is not null and length(`+t.col+`) > 0`, oid.String())
		if err != nil {
			return total, err
		}
		for rows.Next() {
			var id string
			var enc []byte
			if err := rows.Scan(&id, &enc); err != nil {
				rows.Close()
				return total, err
			}
			if !s.needsOrgSeal(octx, oid, enc) {
				continue
			}
			plain, err := s.OpenOrg(octx, oid, enc)
			if err != nil {
				rows.Close()
				return total, err
			}
			next, err := s.SealOrg(octx, oid, plain)
			if err != nil {
				rows.Close()
				return total, err
			}
			_, err = s.DB.Exec(octx, `update flutics.`+t.table+` set `+t.col+` = $2 where `+t.idCol+` = $1`, id, next)
			if err != nil {
				rows.Close()
				return total, err
			}
			total++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return total, err
		}
	}
	if s.Vault != nil {
		tx, err := s.DB.Begin(octx)
		if err != nil {
			return total, err
		}
		defer tx.Rollback(octx)
		ring, err := s.OrgRingReseal(octx, oid)
		if err != nil {
			return total, err
		}
		n, err := s.Vault.Reseal(octx, tx, ring)
		if err != nil {
			return total, err
		}
		total += n
		if err := tx.Commit(octx); err != nil {
			return total, err
		}
	}
	return total, nil
}
