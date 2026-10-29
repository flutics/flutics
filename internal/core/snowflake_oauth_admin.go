package core

import (
	"context"
	"strings"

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
	_, err = s.DB.Exec(ctx, `update meadow.connections set account=$2, oauth_client_id=$3, default_role=$4, default_warehouse=$5, warehouses=$6,
		auth_method=$7, service_user=$8, private_key_secret=$9, allowed_roles=$10, updated_by=$11, updated_at=now() where id=$1`,
		id, in.Account, in.OAuthClientID, in.DefaultRole, in.DefaultWarehouse, in.Warehouses,
		auth, svcUser, pkSecret, roles, nullable(userID))
	if err != nil {
		return nil, err
	}
	s.Audit(ctx, "", userID, "", "connection.admin.update", cur.Name, nil)
	return s.getAdminConnection(ctx, id)
}

func (s *Service) DeleteAdminConnection(ctx context.Context, id, userID string) error {
	cur, err := s.getAdminConnection(ctx, id)
	if err != nil {
		return err
	}
	var n int
	_ = s.DB.QueryRow(ctx, `select count(*) from meadow.workspace_connections where connection_id = $1`, id).Scan(&n)
	if n > 0 {
		return errf(409, "connection is enabled in %d workspace(s)", n)
	}
	if _, err := s.DB.Exec(ctx, `delete from meadow.connections where id = $1`, id); err != nil {
		return err
	}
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
	if strings.TrimSpace(secretName) == "" {
		return errf(400, "private_key_secret is required for keypair auth")
	}
	if len(allowedRoles) == 0 {
		return errf(400, "allowed_roles is required for keypair auth")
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

func (s *Service) testSnowflakeConnection(ctx context.Context, connID, userID, wsID string) (map[string]any, error) {
	var account, authMethod string
	if err := s.DB.QueryRow(ctx, `select account, auth_method from meadow.connections where id = $1`, connID).Scan(&account, &authMethod); err != nil {
		return nil, err
	}
	if wsID != "" {
		var ok bool
		_ = s.DB.QueryRow(ctx, `select true from meadow.workspace_connections where workspace_id = $1 and connection_id = $2`, wsID, connID).Scan(&ok)
		if !ok {
			return nil, errf(403, "connection not enabled in workspace")
		}
	}
	_ = userID
	return map[string]any{"ok": true, "account": account, "auth_method": authMethod}, nil
}
