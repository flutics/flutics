package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"

	"github.com/flutics/flutics/internal/vault"
)

func connectionOAuthVaultName(connID string) string {
	id := strings.ReplaceAll(connID, "-", "")
	if len(id) > 16 {
		id = id[:16]
	}
	return "conn_oauth_" + id
}

func userSnowflakeRefreshVaultName(userID, connID string) string {
	sum := sha256.Sum256([]byte(userID + ":" + connID))
	return "sf_rt_" + hex.EncodeToString(sum[:8])
}

// storeConnectionOAuthSecret writes the OAuth client secret to the instance vault and records the ref on the connection row.
func (s *Service) storeConnectionOAuthSecret(ctx context.Context, connID, actorID, plain string) (string, error) {
	name := connectionOAuthVaultName(connID)
	_, err := s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, name, vault.PutInput{
		Value: []byte(plain), Kind: "generic",
	})
	if err != nil {
		return "", err
	}
	_, err = s.DB.Exec(ctx, `update flutics.connections set oauth_client_secret_secret = $2, oauth_client_secret_enc = null, updated_at = now(), updated_by = nullif($3,'')::uuid where id = $1`,
		connID, name, nullable(actorID))
	return name, err
}

func (s *Service) loadConnectionOAuthSecret(ctx context.Context, connID, secretName string) (string, error) {
	if secretName == "" {
		secretName = connectionOAuthVaultName(connID)
	}
	plain, _, err := s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, secretName)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// MigrateConnectionOAuthSecrets moves legacy sealed oauth_client_secret_enc blobs into the vault (idempotent).
func (s *Service) MigrateConnectionOAuthSecrets(ctx context.Context) error {
	rows, err := s.DB.Query(ctx, `select id, oauth_client_secret_enc from flutics.connections
		where oauth_client_secret_enc is not null and coalesce(oauth_client_secret_secret,'') = ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	ring := s.Ring()
	var migrated, skipped int
	for rows.Next() {
		var id string
		var enc []byte
		if err := rows.Scan(&id, &enc); err != nil {
			return err
		}
		plain, err := ring.Open(enc)
		if err != nil {
			slog.WarnContext(ctx, "skip connection oauth secret migration", "connection_id", id, "err", err)
			skipped++
			continue
		}
		if _, err := s.storeConnectionOAuthSecret(ctx, id, "", string(plain)); err != nil {
			return err
		}
		migrated++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slog.InfoContext(ctx, "connection oauth secret migration", "migrated", migrated, "skipped", skipped)
	return nil
}

func (s *Service) putUserRefreshToken(ctx context.Context, userID, connID, refresh, actorID string) error {
	name := userSnowflakeRefreshVaultName(userID, connID)
	_, err := s.Vault.Put(ctx, vault.Scope{Kind: "user", UserID: userID}, name, vault.PutInput{
		Value: []byte(refresh), Kind: "oauth_refresh_token",
	})
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.snowflake_user_oauth(org_id, user_id, connection_id, refresh_secret, updated_at)
		values ((select u.org_id from flutics.users u where u.id = $2),$2,$1,$3,now())
		on conflict (user_id, connection_id) do update set refresh_secret = excluded.refresh_secret, updated_at = now()`,
		connID, userID, name)
	return err
}

func (s *Service) loadUserRefreshToken(ctx context.Context, userID, connID string) (string, error) {
	var name string
	err := s.DB.QueryRow(ctx, `select refresh_secret from flutics.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID).Scan(&name)
	if noRows(err) || name == "" {
		return "", errf(401, "snowflake not connected")
	}
	if err != nil {
		return "", err
	}
	plain, _, err := s.Vault.Get(ctx, vault.Scope{Kind: "user", UserID: userID}, name)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Service) deleteUserRefreshToken(ctx context.Context, userID, connID string) error {
	var name string
	_ = s.DB.QueryRow(ctx, `select refresh_secret from flutics.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID).Scan(&name)
	_, _ = s.DB.Exec(ctx, `delete from flutics.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID)
	if name != "" {
		_ = s.Vault.Delete(ctx, vault.Scope{Kind: "user", UserID: userID}, name)
	}
	return nil
}

// purgeConnectionVaultSecrets removes Flutics-managed OAuth client secrets and user refresh tokens.
func (s *Service) purgeConnectionVaultSecrets(ctx context.Context, connID string, refs connectionVaultRefs) error {
	if refs.OAuthSecret != "" && refs.OAuthSecret == connectionOAuthVaultName(connID) {
		_ = s.Vault.Delete(ctx, vault.Scope{Kind: "instance"}, refs.OAuthSecret)
	}
	for _, ur := range refs.UserRefresh {
		if ur.Name != "" {
			_ = s.Vault.Delete(ctx, vault.Scope{Kind: "user", UserID: ur.UserID}, ur.Name)
		}
	}
	return nil
}

type connectionVaultRefs struct {
	OAuthSecret string
	UserRefresh []userRefreshVaultRef
}

type userRefreshVaultRef struct {
	UserID string
	Name   string
}

func (s *Service) loadConnectionVaultRefs(ctx context.Context, connID string) (connectionVaultRefs, error) {
	var refs connectionVaultRefs
	err := s.DB.QueryRow(ctx, `select oauth_client_secret_secret from flutics.connections where id = $1`, connID).
		Scan(&refs.OAuthSecret)
	if noRows(err) {
		return refs, ErrNotFound
	}
	if err != nil {
		return refs, err
	}
	rows, err := s.DB.Query(ctx, `select user_id, refresh_secret from flutics.snowflake_user_oauth where connection_id = $1`, connID)
	if err != nil {
		return refs, err
	}
	defer rows.Close()
	for rows.Next() {
		var ur userRefreshVaultRef
		if err := rows.Scan(&ur.UserID, &ur.Name); err != nil {
			return refs, err
		}
		refs.UserRefresh = append(refs.UserRefresh, ur)
	}
	return refs, rows.Err()
}
