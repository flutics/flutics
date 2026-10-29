package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"

	"github.com/meadow-platform/meadow/internal/vault"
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
	_, err = s.DB.Exec(ctx, `update meadow.connections set oauth_client_secret_secret = $2, oauth_client_secret_enc = null, updated_at = now(), updated_by = nullif($3,'')::uuid where id = $1`,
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
	rows, err := s.DB.Query(ctx, `select id, oauth_client_secret_enc from meadow.connections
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
	_, err = s.DB.Exec(ctx, `insert into meadow.snowflake_user_oauth(user_id, connection_id, refresh_secret, updated_at)
		values ($1,$2,$3,now()) on conflict (user_id, connection_id) do update set refresh_secret = excluded.refresh_secret, updated_at = now()`,
		userID, connID, name)
	return err
}

func (s *Service) loadUserRefreshToken(ctx context.Context, userID, connID string) (string, error) {
	var name string
	err := s.DB.QueryRow(ctx, `select refresh_secret from meadow.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID).Scan(&name)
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
	_ = s.DB.QueryRow(ctx, `select refresh_secret from meadow.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID).Scan(&name)
	_, _ = s.DB.Exec(ctx, `delete from meadow.snowflake_user_oauth where user_id = $1 and connection_id = $2`, userID, connID)
	if name != "" {
		_ = s.Vault.Delete(ctx, vault.Scope{Kind: "user", UserID: userID}, name)
	}
	return nil
}

// purgeConnectionVaultSecrets removes OAuth client secret, keypair private key, and all user refresh tokens for a connection.
func (s *Service) purgeConnectionVaultSecrets(ctx context.Context, refs connectionVaultRefs) error {
	scope := vault.Scope{Kind: "instance"}
	if refs.OAuthSecret != "" {
		_ = s.Vault.Delete(ctx, scope, refs.OAuthSecret)
	}
	if refs.PrivateKey != "" {
		_ = s.Vault.Delete(ctx, scope, refs.PrivateKey)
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
	PrivateKey  string
	UserRefresh []userRefreshVaultRef
}

type userRefreshVaultRef struct {
	UserID string
	Name   string
}

func (s *Service) loadConnectionVaultRefs(ctx context.Context, connID string) (connectionVaultRefs, error) {
	var refs connectionVaultRefs
	err := s.DB.QueryRow(ctx, `select oauth_client_secret_secret, private_key_secret from meadow.connections where id = $1`, connID).
		Scan(&refs.OAuthSecret, &refs.PrivateKey)
	if noRows(err) {
		return refs, ErrNotFound
	}
	if err != nil {
		return refs, err
	}
	rows, err := s.DB.Query(ctx, `select user_id, refresh_secret from meadow.snowflake_user_oauth where connection_id = $1`, connID)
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
