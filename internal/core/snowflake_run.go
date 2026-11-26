package core

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/snowflake"
	"github.com/flutics/flutics/internal/vault"
)

type sfGrant struct {
	ConnectionID     string
	Alias            string
	Account          string
	AuthMethod       string
	ServiceUser      string
	PrivateKeySecret string
	OAuthClientID    string
	OAuthSecretName  string
	DefaultRole      string
	DefaultWarehouse string
	Warehouses       []string
	AllowedRoles     []string
	GrantRoles       []string
	RequireGroup     string
	MaxConcurrent    int
}

func (s *Service) loadSnowflakeGrant(ctx context.Context, wsID, alias string) (*sfGrant, error) {
	g := &sfGrant{}
	err := s.DB.QueryRow(ctx, `select c.id, wc.alias, c.account, c.auth_method, c.service_user, c.private_key_secret,
		c.oauth_client_id, c.oauth_client_secret_secret, c.default_role, c.default_warehouse, c.warehouses, c.allowed_roles, wc.allowed_roles, wc.require_group, c.max_concurrent
		from flutics.workspace_connections wc join flutics.connections c on c.id = wc.connection_id
		where wc.workspace_id = $1 and wc.alias = $2
		and (c.availability = 'all' or exists(select 1 from flutics.connection_availability a where a.connection_id = c.id and a.workspace_id = wc.workspace_id))`, wsID, alias).Scan(
		&g.ConnectionID, &g.Alias, &g.Account, &g.AuthMethod, &g.ServiceUser, &g.PrivateKeySecret,
		&g.OAuthClientID, &g.OAuthSecretName, &g.DefaultRole, &g.DefaultWarehouse, &g.Warehouses, &g.AllowedRoles, &g.GrantRoles, &g.RequireGroup, &g.MaxConcurrent)
	if noRows(err) {
		return nil, errf(409, "connection_not_enabled")
	}
	if err != nil {
		return nil, err
	}
	return g, nil
}

func (s *Service) runSnowflakeQuery(ctx context.Context, rt *appRuntime, cq *manifest.CompiledQuery, params []any, id *Identity, start time.Time) (*Result, error) {
	if id == nil || id.UserID == "" || id.Kind == "anonymous" || id.Kind == "external" {
		return nil, codedErr(403, "snowflake_forbidden", "Snowflake queries require a signed-in workspace member")
	}
	g, err := s.loadSnowflakeGrant(ctx, rt.WorkspaceID, cq.Query.Connection)
	if err != nil {
		return nil, err
	}
	if err := s.requireConnectionUse(ctx, id.UserID, rt.WorkspaceID, g.ConnectionID); err != nil {
		return nil, err
	}
	if g.RequireGroup != "" && !identityHasGroup(id, g.RequireGroup) {
		return nil, errf(403, "missing required group %s", g.RequireGroup)
	}
	if cq.Query.Require != "" && !identityHasGroup(id, cq.Query.Require) {
		return nil, errf(403, "missing required group %s", cq.Query.Require)
	}
	role := cq.Query.Role
	if role == "" {
		role = g.DefaultRole
	}
	if strings.TrimSpace(role) == "" {
		return nil, codedErr(422, "snowflake_role_required", "Snowflake query requires a role")
	}
	wh := cq.Query.Warehouse
	if wh == "" {
		wh = g.DefaultWarehouse
	}
	if role != "" && len(g.AllowedRoles) > 0 && !containsFold(g.AllowedRoles, role) {
		return nil, codedErr(403, "snowflake_role_denied", "role %q is not allowed", role)
	}
	if len(g.GrantRoles) > 0 && role != "" && !containsFold(g.GrantRoles, role) {
		return nil, codedErr(403, "snowflake_role_denied", "role %q is not allowed for this workspace grant", role)
	}
	if len(g.Warehouses) > 0 && wh != "" && !containsFold(g.Warehouses, wh) {
		return nil, codedErr(503, "snowflake_warehouse_unavailable", "warehouse %q is not allowed", wh)
	}
	var sfBinds []snowflake.Bind
	for i, name := range cq.Params {
		arg := cq.Args[name]
		if arg == nil {
			arg = &manifest.Arg{Type: "text"}
		}
		var raw any
		if i < len(params) {
			raw = params[i]
		}
		b, err := snowflakeBindArg(arg, raw)
		if err != nil {
			return nil, err
		}
		sfBinds = append(sfBinds, b)
	}
	rm := RequestMetaFrom(ctx)
	tag, _ := json.Marshal(map[string]string{
		"flutics": "query", "ws": rt.WorkspaceSlug, "app": rt.Slug, "query": cq.Query.ID, "user": id.UserID,
		"instance": s.Cfg.InstanceID, "correlation_id": rm.CorrelationID,
	})
	maxRows, maxBytes, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, cq.Query.Limits)
	st := snowflake.Statement{
		SQL: cq.SQL, Binds: sfBinds, Role: role, Warehouse: wh,
		Database: cq.Query.Database, Schema: cq.Query.Schema,
		Timeout: timeout, QueryTag: string(tag), MaxRows: maxRows, MaxBytes: maxBytes,
	}
	auth, err := s.snowflakeAuth(ctx, rt.WorkspaceID, g, id)
	if err != nil {
		return nil, err
	}
	sem, err := s.snowflakeLimiter().acquire(ctx, g.ConnectionID, g.MaxConcurrent)
	if err != nil {
		return nil, err
	}
	defer s.snowflakeLimiter().release(sem)
	exec := s.snowflakeExecutor(rt.WorkspaceID)
	out, err := exec.Execute(ctx, g.Account, auth, st)
	if err != nil && g.AuthMethod == "oauth_user" && snowflakeStatementUnauthorized(err) {
		s.sfOAuthTokens.Invalidate(snowflake.OAuthCacheKey(id.UserID, g.ConnectionID))
		auth, err = s.snowflakeAuth(ctx, rt.WorkspaceID, g, id)
		if err != nil {
			return nil, err
		}
		out, err = exec.Execute(ctx, g.Account, auth, st)
	}
	if err != nil {
		if g.AuthMethod == "oauth_user" {
			var tok *snowflake.OAuthTokenError
			if errors.As(err, &tok) && tok.Code == "invalid_grant" {
				_ = s.deleteUserRefreshToken(ctx, id.UserID, g.ConnectionID)
				s.sfOAuthTokens.Invalidate(snowflake.OAuthCacheKey(id.UserID, g.ConnectionID))
			}
		}
		e := mapSnowflakeExecErr(err)
		if apiErr, ok := AsError(e); ok {
			if g.AuthMethod == "oauth_user" && (apiErr.Code == "snowflake_auth_required" || apiErr.Code == "snowflake_auth_failed") {
				apiErr.Code = "snowflake_auth_required"
				apiErr.Status = 401
				apiErr.Detail = snowflakeAuthRequiredDetail(g.ConnectionID, "")
			}
		}
		return nil, e
	}
	res := &Result{Columns: []string{}, Rows: []map[string]any{}}
	for _, c := range out.Columns {
		res.Columns = append(res.Columns, c.Name)
	}
	for _, row := range out.Rows {
		m := map[string]any{}
		for i, v := range row {
			if i < len(res.Columns) {
				m[res.Columns[i]] = v
			}
		}
		res.Rows = append(res.Rows, m)
	}
	res.RowCount = len(res.Rows)
	res.Truncated = out.Truncated
	res.Ms = float64(time.Since(start).Microseconds()) / 1000
	s.Usage.Add("queries", 1)
	s.Audit(ctx, rt.WorkspaceID, id.UserID, "", "query.run", rt.Slug+"."+cq.Query.ID, map[string]any{
		"connection": g.Alias, "auth_method": g.AuthMethod, "role": role, "warehouse": wh,
		"rows": res.RowCount, "ms": res.Ms, "snowflake_query_id": out.QueryID,
	})
	return res, nil
}

func snowflakeStatementUnauthorized(err error) bool {
	var api *snowflake.APIError
	if errors.As(err, &api) {
		return api.HTTPStatus == 401 && (api.FluticsCode == "snowflake_auth_failed" || api.SnowflakeCode == "390318" || api.SnowflakeCode == "390422")
	}
	return false
}

func (s *Service) snowflakeAuth(ctx context.Context, wsID string, g *sfGrant, id *Identity) (snowflake.Auth, error) {
	if g.AuthMethod == "keypair" {
		key, ver, err := s.loadKeypairKey(ctx, g.PrivateKeySecret)
		if err != nil {
			return nil, err
		}
		return &snowflake.KeypairAuth{Account: g.Account, User: g.ServiceUser, Key: key, SecretVersion: ver}, nil
	}
	secret, err := s.loadConnectionOAuthSecret(ctx, g.ConnectionID, g.OAuthSecretName)
	if err != nil {
		return nil, codedErr(502, "snowflake_auth_failed", "OAuth client secret unavailable")
	}
	uid := id.UserID
	return &snowflake.OAuthUserAuth{
		Account: g.Account, ClientID: g.OAuthClientID, ClientSecret: secret,
		Client:   s.snowflakeOAuthClient(wsID),
		Cache:    &s.sfOAuthTokens,
		CacheKey: snowflake.OAuthCacheKey(uid, g.ConnectionID),
		LoadRefresh: func(ctx context.Context) (string, error) {
			return s.loadUserRefreshToken(ctx, uid, g.ConnectionID)
		},
		StoreRefresh: func(ctx context.Context, refresh string) error {
			return s.putUserRefreshToken(ctx, uid, g.ConnectionID, refresh, uid)
		},
		OnInvalidGrant: func(ctx context.Context) error {
			s.sfOAuthTokens.Invalidate(snowflake.OAuthCacheKey(uid, g.ConnectionID))
			return s.deleteUserRefreshToken(ctx, uid, g.ConnectionID)
		},
	}, nil
}

func (s *Service) loadKeypairKey(ctx context.Context, secretName string) (*rsa.PrivateKey, int, error) {
	if secretName == "" {
		return nil, 0, errf(502, "snowflake_auth_failed")
	}
	pemBytes, meta, err := s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, secretName)
	if err != nil {
		return nil, 0, codedErr(502, "snowflake_auth_failed", "private key unavailable")
	}
	key, err := snowflake.ParsePKCS8PrivateKey(pemBytes)
	if err != nil {
		return nil, 0, codedErr(502, "snowflake_auth_failed", "invalid private key")
	}
	return key, meta.Version, nil
}
