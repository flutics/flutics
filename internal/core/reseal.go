package core

import (
	"context"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

// ResealReport counts re-encrypted sealed columns.
type ResealReport struct {
	InstanceSettings int `json:"instance_settings"`
	IdPConfigs       int `json:"idp_configs"`
	Connections      int `json:"connections"`
	DirectorySyncs   int `json:"directory_syncs"`
	Secrets          int `json:"secrets"`
}

type sealedRow struct {
	key string
	enc []byte
}

type sealedWS struct {
	ws  string
	enc []byte
}

type sealedID struct {
	id  string
	enc []byte
}

// Reseal re-encrypts every sealed column under the current FLUTICS_SECRET (idempotent).
func (s *Service) Reseal(ctx context.Context) (ResealReport, error) {
	var rep ResealReport
	if s.orgDEKEnabled() {
		sys := org.WithSystem(ctx)
		rows, err := s.DB.Query(sys, `select id from flutics.orgs`)
		if err != nil {
			return rep, err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return rep, err
			}
			n, err := s.resealOrgSecrets(org.WithContext(sys, org.ID(id)), org.ID(id))
			if err != nil {
				return rep, err
			}
			rep.InstanceSettings += n
		}
		return rep, rows.Err()
	}
	ring := s.RingReseal()
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return rep, err
	}
	defer tx.Rollback(ctx)

	settings := []sealedRow{}
	rows, err := tx.Query(ctx, `select key, secrets_enc from flutics.instance_settings
		where secrets_enc is not null and length(secrets_enc) > 0 for update`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var r sealedRow
		if err := rows.Scan(&r.key, &r.enc); err != nil {
			rows.Close()
			return rep, err
		}
		settings = append(settings, r)
	}
	rows.Close()

	for _, r := range settings {
		if !ring.NeedsReseal(r.enc) {
			continue
		}
		plain, err := ring.Open(r.enc)
		if err != nil {
			return rep, errf(500, "decrypt %s secrets: %v", r.key, err)
		}
		next, err := ring.Seal(plain)
		if err != nil {
			return rep, err
		}
		if _, err := tx.Exec(ctx, `update flutics.instance_settings set secrets_enc = $2 where key = $1`, r.key, next); err != nil {
			return rep, err
		}
		rep.InstanceSettings++
	}

	idps := []sealedWS{}
	rows, err = tx.Query(ctx, `select workspace_id, client_secret_enc from flutics.idp_configs
		where client_secret_enc is not null and length(client_secret_enc) > 0 for update`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var r sealedWS
		if err := rows.Scan(&r.ws, &r.enc); err != nil {
			rows.Close()
			return rep, err
		}
		idps = append(idps, r)
	}
	rows.Close()

	for _, r := range idps {
		if !ring.NeedsReseal(r.enc) {
			continue
		}
		plain, err := ring.Open(r.enc)
		if err != nil {
			return rep, err
		}
		next, err := ring.Seal(plain)
		if err != nil {
			return rep, err
		}
		if _, err := tx.Exec(ctx, `update flutics.idp_configs set client_secret_enc = $2 where workspace_id = $1`, r.ws, next); err != nil {
			return rep, err
		}
		rep.IdPConfigs++
	}

	conns := []sealedID{}
	rows, err = tx.Query(ctx, `select id, oauth_client_secret_enc from flutics.connections
		where oauth_client_secret_enc is not null and length(oauth_client_secret_enc) > 0 for update`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var r sealedID
		if err := rows.Scan(&r.id, &r.enc); err != nil {
			rows.Close()
			return rep, err
		}
		conns = append(conns, r)
	}
	rows.Close()

	for _, r := range conns {
		if !ring.NeedsReseal(r.enc) {
			continue
		}
		plain, err := ring.Open(r.enc)
		if err != nil {
			return rep, err
		}
		next, err := ring.Seal(plain)
		if err != nil {
			return rep, err
		}
		if _, err := tx.Exec(ctx, `update flutics.connections set oauth_client_secret_enc = $2 where id = $1`, r.id, next); err != nil {
			return rep, err
		}
		rep.Connections++
	}

	dirRows := []sealedWS{}
	rows, err = tx.Query(ctx, `select workspace_id, credentials_enc from flutics.directory_syncs
		where credentials_enc is not null and length(credentials_enc) > 0 for update`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var r sealedWS
		if err := rows.Scan(&r.ws, &r.enc); err != nil {
			rows.Close()
			return rep, err
		}
		dirRows = append(dirRows, r)
	}
	rows.Close()

	for _, r := range dirRows {
		if !ring.NeedsReseal(r.enc) {
			continue
		}
		plain, err := ring.Open(r.enc)
		if err != nil {
			return rep, err
		}
		next, err := ring.Seal(plain)
		if err != nil {
			return rep, err
		}
		if _, err := tx.Exec(ctx, `update flutics.directory_syncs set credentials_enc = $2 where workspace_id = $1`, r.ws, next); err != nil {
			return rep, err
		}
		rep.DirectorySyncs++
	}

	if s.Vault != nil {
		n, err := s.Vault.Reseal(ctx, tx, ring)
		if err != nil {
			return rep, err
		}
		rep.Secrets = n
	}

	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	return rep, nil
}
