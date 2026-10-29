package core

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/vault"
)

func (s *Service) initSnowflakeClient() snowflake.Executor {
	if s.sfExec != nil {
		return s.sfExec
	}
	c := &snowflake.Client{
		HTTP: &http.Client{Timeout: 120 * time.Second},
		BaseURL: func(account string) string {
			if s.SnowflakeBaseURL != nil {
				return s.SnowflakeBaseURL(account)
			}
			return "https://" + account + ".snowflakecomputing.com"
		},
	}
	s.sfExec = c
	return c
}

type sfGrant struct {
	ConnectionID     string
	Alias            string
	Account          string
	AuthMethod       string
	ServiceUser      string
	PrivateKeySecret string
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
		c.default_role, c.default_warehouse, c.warehouses, c.allowed_roles, wc.allowed_roles, wc.require_group, c.max_concurrent
		from meadow.workspace_connections wc join meadow.connections c on c.id = wc.connection_id
		where wc.workspace_id = $1 and wc.alias = $2`, wsID, alias).Scan(
		&g.ConnectionID, &g.Alias, &g.Account, &g.AuthMethod, &g.ServiceUser, &g.PrivateKeySecret,
		&g.DefaultRole, &g.DefaultWarehouse, &g.Warehouses, &g.AllowedRoles, &g.GrantRoles, &g.RequireGroup, &g.MaxConcurrent)
	if noRows(err) {
		return nil, errf(409, "connection_not_enabled")
	}
	if err != nil {
		return nil, err
	}
	return g, nil
}

func (s *Service) runSnowflakeQuery(ctx context.Context, rt *appRuntime, cq *manifest.CompiledQuery, params []any, id *Identity, start time.Time) (*Result, error) {
	g, err := s.loadSnowflakeGrant(ctx, rt.WorkspaceID, cq.Query.Connection)
	if err != nil {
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
	for i := range cq.Params {
		val := fmt.Sprint(params[i])
		sfBinds = append(sfBinds, snowflake.Bind{Type: "TEXT", Value: &val})
	}
	tag, _ := json.Marshal(map[string]string{"meadow": "test", "ws": rt.WorkspaceSlug, "app": rt.Slug, "query": cq.Query.ID, "user": id.UserID})
	maxRows, maxBytes, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, cq.Query.Limits)
	st := snowflake.Statement{
		SQL: cq.SQL, Binds: sfBinds, Role: role, Warehouse: wh,
		Database: cq.Query.Database, Schema: cq.Query.Schema,
		Timeout: timeout, QueryTag: string(tag), MaxRows: maxRows, MaxBytes: maxBytes,
	}
	var auth snowflake.Auth
	if g.AuthMethod == "keypair" {
		key, err := s.loadKeypairKey(ctx, g.PrivateKeySecret)
		if err != nil {
			return nil, err
		}
		auth = &snowflake.KeypairAuth{Account: g.Account, User: g.ServiceUser, Key: key}
	} else {
		return nil, codedErr(401, "snowflake_auth_required", "connect Snowflake OAuth first")
	}
	out, err := s.initSnowflakeClient().Execute(ctx, g.Account, auth, st)
	if err != nil {
		return nil, codedErr(502, "snowflake_unavailable", "%v", err)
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

func (s *Service) loadKeypairKey(ctx context.Context, secretName string) (*rsa.PrivateKey, error) {
	if secretName == "" {
		return nil, errf(502, "snowflake_auth_failed")
	}
	pemBytes, _, err := s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, secretName)
	if err != nil {
		return nil, codedErr(502, "snowflake_auth_failed", "private key unavailable")
	}
	return snowflake.ParsePKCS8PrivateKey(pemBytes)
}
