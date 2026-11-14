package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/vault"
)

// DisableWorkspaceConnection removes a workspace opt-in grant (does not delete the global connection).
func (s *Service) DisableWorkspaceConnection(ctx context.Context, wsID, connID, userID string) error {
	cur, err := s.getConnection(ctx, wsID, connID)
	if err != nil {
		return err
	}
	if len(cur.UsedBy) > 0 {
		names := []string{}
		for _, a := range cur.UsedBy {
			names = append(names, a.Name)
		}
		return errf(409, "%s is used by %s", cur.Name, strings.Join(names, ", "))
	}
	if _, err := s.DB.Exec(ctx, `delete from meadow.workspace_connections where workspace_id = $1 and connection_id = $2`, wsID, connID); err != nil {
		return err
	}
	s.Audit(ctx, wsID, userID, "", "connection.disable", cur.Name, nil)
	return nil
}

func (s *Service) UpdateAdminConnection(ctx context.Context, id, userID string, in AdminConnectionInput) (*AdminConnectionInfo, error) {
	cur, err := s.getAdminConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Name != "" && in.Name != cur.Name {
		return nil, errf(400, "connection name cannot be changed")
	}
	if err := in.ConnectionInput.normalize(false); err != nil {
		return nil, err
	}
	auth := adminAuthMethod(cur.AuthMethod, in.AuthMethod)
	if auth != "oauth_user" && auth != "keypair" {
		return nil, errf(400, "auth_method must be oauth_user or keypair")
	}
	svcUser := orDefault(in.ServiceUser, cur.ServiceUser)
	pkSecret := orDefault(in.PrivateKeySecret, cur.PrivateKeySecret)
	roles := in.AllowedRoles
	if len(roles) == 0 {
		roles = cur.AllowedRoles
	}
	if auth == "keypair" {
		if err := s.validateKeypairConnection(ctx, svcUser, pkSecret, roles); err != nil {
			return nil, err
		}
	}
	if in.OAuthClientSecret != "" {
		if _, err := s.storeConnectionOAuthSecret(ctx, id, userID, in.OAuthClientSecret); err != nil {
			return nil, err
		}
	}
	invalidateTokens := auth != cur.AuthMethod ||
		(in.Account != "" && !strings.EqualFold(in.Account, cur.Account)) ||
		(in.OAuthClientID != "" && in.OAuthClientID != cur.OAuthClientID) ||
		in.OAuthClientSecret != ""
	_, err = s.DB.Exec(ctx, `update meadow.connections set account=$2, oauth_client_id=$3, default_role=$4, default_warehouse=$5, warehouses=$6,
		auth_method=$7, service_user=$8, private_key_secret=$9, allowed_roles=$10, updated_by=$11, updated_at=now() where id=$1`,
		id, in.Account, in.OAuthClientID, in.DefaultRole, in.DefaultWarehouse, in.Warehouses,
		auth, svcUser, pkSecret, roles, nullable(userID))
	if err != nil {
		return nil, err
	}
	if invalidateTokens {
		s.sfOAuthTokens.InvalidateConnection(id)
	}
	// The edit form sends availability with the rest of the fields; apply it here
	// instead of silently dropping it (older clients omit it and keep the current value).
	if avail := strings.TrimSpace(in.Availability); avail != "" {
		if avail != "all" && avail != "selected" {
			return nil, errf(400, "availability must be all or selected")
		}
		if _, err := s.DB.Exec(ctx, `update meadow.connections set availability = $2 where id = $1`, id, avail); err != nil {
			return nil, err
		}
		if err := s.setConnectionAvailability(ctx, id, avail, in.WorkspaceIDs); err != nil {
			return nil, err
		}
	}
	s.Audit(ctx, "", userID, "", "connection.admin.update", cur.Name, nil)
	return s.getAdminConnection(ctx, id)
}

func (s *Service) DeleteAdminConnection(ctx context.Context, id, userID string) error {
	cur, err := s.getAdminConnection(ctx, id)
	if err != nil {
		return err
	}
	vaultRefs, err := s.loadConnectionVaultRefs(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from meadow.snowflake_user_oauth where connection_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from meadow.snowflake_oauth_pending where connection_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from meadow.workspace_connections where connection_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from meadow.connection_availability where connection_id = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from meadow.connections where id = $1`, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if err := s.purgeConnectionVaultSecrets(ctx, id, vaultRefs); err != nil {
		return err
	}
	s.sfOAuthTokens.InvalidateConnection(id)
	s.Audit(ctx, "", userID, "", "connection.admin.delete", cur.Name, nil)
	return nil
}

func (s *Service) SetAdminConnectionAvailability(ctx context.Context, id, userID, avail string, wsIDs []string) error {
	if _, err := s.getAdminConnection(ctx, id); err != nil {
		return err
	}
	if avail == "" {
		avail = "selected"
	}
	if _, err := s.DB.Exec(ctx, `update meadow.connections set availability = $2, updated_at = now() where id = $1`, id, avail); err != nil {
		return err
	}
	if err := s.setConnectionAvailability(ctx, id, avail, wsIDs); err != nil {
		return err
	}
	s.Audit(ctx, "", userID, "", "connection.admin.availability", id, map[string]any{"availability": avail})
	return nil
}

func adminAuthMethod(cur, in string) string {
	in = strings.TrimSpace(in)
	if in != "" {
		return in
	}
	if cur != "" {
		return cur
	}
	return "oauth_user"
}

func (s *Service) validateKeypairConnection(ctx context.Context, serviceUser, secretName string, allowedRoles []string) error {
	if strings.TrimSpace(serviceUser) == "" {
		return errf(400, "service_user is required for keypair auth")
	}
	if !manifest.ValidSnowflakeIdent(serviceUser) {
		return errf(400, "service_user must be an unquoted Snowflake identifier")
	}
	if strings.TrimSpace(secretName) == "" {
		return errf(400, "private_key_secret is required for keypair auth")
	}
	if len(allowedRoles) == 0 {
		return errf(400, "allowed_roles is required for keypair auth")
	}
	for _, r := range allowedRoles {
		if !manifest.ValidSnowflakeIdent(strings.TrimSpace(r)) {
			return errf(400, "allowed_roles entries must be unquoted Snowflake identifiers")
		}
	}
	pemBytes, _, err := s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, secretName)
	if err != nil {
		return errf(400, "private_key_secret not found in instance vault")
	}
	if _, err := snowflake.ParsePKCS8PrivateKey(pemBytes); err != nil {
		return errf(400, "private_key_secret must be PKCS#8 RSA >= 2048 bits")
	}
	return nil
}

func (s *Service) TestAdminSnowflakeConnection(ctx context.Context, connID, userID string) (map[string]any, error) {
	return s.testSnowflakeConnection(ctx, connID, userID, "")
}

func (s *Service) TestWorkspaceSnowflakeConnection(ctx context.Context, wsID, connID, userID string) (map[string]any, error) {
	return s.testSnowflakeConnection(ctx, connID, userID, wsID)
}

// snowflakeTestSQL shows who the connection runs as.
const snowflakeTestSQL = "SELECT CURRENT_USER(), CURRENT_ROLE(), CURRENT_WAREHOUSE()"

func (s *Service) testSnowflakeConnection(ctx context.Context, connID, userID, wsID string) (map[string]any, error) {
	out, account, authMethod, err := s.runAdminSnowflakeSQL(ctx, connID, userID, wsID, snowflakeTestSQL)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"ok": true, "account": account, "auth_method": authMethod, "rows": len(out.Rows), "snowflake_query_id": out.QueryID,
		"current_user": "", "current_role": "", "current_warehouse": ""}
	if len(out.Rows) > 0 {
		for i, k := range []string{"current_user", "current_role", "current_warehouse"} {
			if i < len(out.Rows[0]) && out.Rows[0][i] != nil {
				res[k] = fmt.Sprint(out.Rows[0][i])
			}
		}
	}
	return res, nil
}

// ListAdminConnectionWarehouses runs SHOW WAREHOUSES with the caller's credentials
// (their own OAuth token for user-OAuth connections) and returns the names.
func (s *Service) ListAdminConnectionWarehouses(ctx context.Context, connID, userID string) ([]string, error) {
	out, _, _, err := s.runAdminSnowflakeSQL(ctx, connID, userID, "", "show warehouses")
	if err != nil {
		return nil, err
	}
	return resultColumnStrings(out, "name"), nil
}

func resultColumnStrings(out *snowflake.Result, col string) []string {
	names := []string{}
	if out == nil {
		return names
	}
	idx := -1
	for i, c := range out.Columns {
		if strings.EqualFold(c.Name, col) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return names
	}
	for _, r := range out.Rows {
		if idx < len(r) && r[idx] != nil {
			if v := strings.TrimSpace(fmt.Sprint(r[idx])); v != "" {
				names = append(names, v)
			}
		}
	}
	return names
}

func (s *Service) runAdminSnowflakeSQL(ctx context.Context, connID, userID, wsID, sql string) (*snowflake.Result, string, string, error) {
	var account, authMethod, defaultRole, defaultWh, svcUser, pkSecret string
	var warehouses []string
	if err := s.DB.QueryRow(ctx, `select account, auth_method, default_role, default_warehouse, warehouses, service_user, private_key_secret from meadow.connections where id = $1`, connID).
		Scan(&account, &authMethod, &defaultRole, &defaultWh, &warehouses, &svcUser, &pkSecret); err != nil {
		return nil, "", "", err
	}
	if wsID != "" {
		var ok bool
		_ = s.DB.QueryRow(ctx, `select true from meadow.workspace_connections where workspace_id = $1 and connection_id = $2`, wsID, connID).Scan(&ok)
		if !ok {
			return nil, "", "", errf(403, "connection not enabled in workspace")
		}
	}
	st := snowflake.Statement{SQL: sql, Role: defaultRole, Warehouse: defaultWh, Timeout: 30 * time.Second}
	if st.Role == "" && authMethod == "keypair" {
		return nil, "", "", codedErr(422, "snowflake_role_required", "default_role is required to test keypair connections")
	}
	var auth snowflake.Auth
	switch authMethod {
	case "keypair":
		key, ver, err := s.loadKeypairKey(ctx, pkSecret)
		if err != nil {
			return nil, "", "", mapSnowflakeExecErr(err)
		}
		auth = &snowflake.KeypairAuth{Account: account, User: svcUser, Key: key, SecretVersion: ver}
	case "oauth_user":
		var clientID, secretName string
		if err := s.DB.QueryRow(ctx, `select oauth_client_id, oauth_client_secret_secret from meadow.connections where id=$1`, connID).Scan(&clientID, &secretName); err != nil {
			return nil, "", "", err
		}
		secret, err := s.loadConnectionOAuthSecret(ctx, connID, secretName)
		if err != nil {
			return nil, "", "", mapSnowflakeExecErr(err)
		}
		var ws string
		if wsID != "" {
			ws = wsID
		} else {
			_ = s.DB.QueryRow(ctx, `select workspace_id from meadow.workspace_connections where connection_id = $1 limit 1`, connID).Scan(&ws)
		}
		oauth := &snowflake.OAuthUserAuth{
			Account: account, ClientID: clientID, ClientSecret: secret,
			Client:   s.snowflakeOAuthClient(ws),
			Cache:    &s.sfOAuthTokens,
			CacheKey: snowflake.OAuthCacheKey(userID, connID),
			LoadRefresh: func(ctx context.Context) (string, error) {
				if userID == "" {
					return "", fmt.Errorf("no refresh token")
				}
				return s.loadUserRefreshToken(ctx, userID, connID)
			},
			StoreRefresh: func(ctx context.Context, refresh string) error {
				return s.putUserRefreshToken(ctx, userID, connID, refresh, userID)
			},
		}
		oauthCtx := snowflake.WithOAuthUserKey(ctx, userID, connID)
		if _, _, err := oauth.Header(oauthCtx); err != nil {
			e := mapSnowflakeExecErr(err)
			if ae, ok := AsError(e); ok && ae.Code == "snowflake_auth_required" {
				if wsID == "" {
					ae.Msg = "User OAuth tests run as you: use Connect & test to sign in to Snowflake, then the test runs automatically"
					ae.Detail = map[string]any{"connection_id": connID, "connect_url": "/api/v1/admin/connections/" + connID + "/oauth/start"}
				} else {
					ae.Msg = "User OAuth tests run as you: connect your own Snowflake account first (Settings → My connections), then test again"
					ae.Detail = snowflakeAuthRequiredDetail(connID, s.snowflakeSettingsReturn(ctx, userID, connID, "account/my-connections"))
				}
			}
			return nil, "", "", e
		}
		auth = oauth
	default:
		return nil, "", "", errf(400, "unsupported auth_method %s", authMethod)
	}
	_ = warehouses
	out, err := s.snowflakeExecutor(wsID).Execute(ctx, account, auth, st)
	if err != nil {
		return nil, "", "", mapSnowflakeExecErr(err)
	}
	return out, account, authMethod, nil
}
