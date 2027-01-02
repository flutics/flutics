package core

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// Session is an authenticated browser session.
type Session struct {
	UserID    string
	OrgID     string
	CSRF      string
	ExpiresAt time.Time
}

const SessionTTL = 7 * 24 * time.Hour

// Login verifies local credentials. The error is deliberately generic.
func (s *Service) Login(ctx context.Context, email, password string) (*User, error) {
	bad := errf(401, "invalid email or password")
	u, err := s.FindUserByEmail(ctx, email)
	if err != nil {
		if err := auth.BurnTime(ctx, password); err != nil {
			if e, ok := AuthPasswordHTTPError(err); ok {
				return nil, e
			}
			return nil, err
		}
		return nil, bad
	}
	var ok bool
	if u.PasswordHash != nil {
		ok, err = auth.VerifyPassword(ctx, *u.PasswordHash, password)
	} else {
		err = auth.BurnTime(ctx, password)
		ok = false
	}
	if err != nil {
		if e, ok2 := AuthPasswordHTTPError(err); ok2 {
			return nil, e
		}
		return nil, err
	}
	if !ok {
		return nil, bad
	}
	if u.Status != "active" {
		return nil, errf(403, "this account is suspended")
	}
	// Workspaces that require SSO block password sign-in for everyone except their admins.
	// An instance-wide provider carries the setting for every workspace.
	var blocked bool
	s.DB.QueryRow(ctx, `select exists(
		select 1 from flutics.idp_configs c
		left join flutics.workspace_members m on m.workspace_id = c.workspace_id and m.user_id = $1
		where c.enabled and c.require_sso
		  and (c.workspace_id is null or m.user_id is not null))`, u.ID).Scan(&blocked)
	if blocked {
		ws, _ := s.ListUserWorkspaces(ctx, u.ID)
		admin := false
		for _, w := range ws {
			for _, p := range w.Perms {
				if p == rbac.WorkspacesUpdate {
					admin = true
				}
			}
		}
		if !admin {
			return nil, errf(403, "your workspace requires single sign-on")
		}
	}
	return u, nil
}

// CreateSession stores a new session and returns the raw cookie value.
func (s *Service) CreateSession(ctx context.Context, userID, ip, ua string) (string, *Session, error) {
	tok := auth.NewToken("")
	sess := &Session{UserID: userID, CSRF: auth.NewToken(""), ExpiresAt: time.Now().Add(SessionTTL)}
	var orgID string
	if o, ok := RequestOrgFrom(ctx); ok {
		orgID = o.ID.String()
		sess.OrgID = orgID
	} else if id, ok := org.FromContext(ctx); ok && id != (org.ID{}) {
		orgID = id.String()
		sess.OrgID = orgID
	} else if s.Cfg.Cell.Mode {
		return "", nil, errf(401, "missing org")
	} else {
		orgID = org.DefaultID.String()
		sess.OrgID = orgID
	}
	if _, err := s.DB.Exec(ctx, `insert into flutics.sessions(id_hash, user_id, org_id, csrf_token, expires_at, ip, user_agent) values ($1,$2,$3,$4,$5,$6,$7)`,
		auth.HashToken(tok), userID, orgID, sess.CSRF, sess.ExpiresAt, ip, truncate(ua, 300)); err != nil {
		return "", nil, err
	}
	s.DB.Exec(ctx, `update flutics.users set last_active_at = now() where id = $1`, userID)
	return tok, sess, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// SessionByToken resolves a session cookie via flutics.lookup_session_by_hash (no RLS bypass).
func (s *Service) SessionByToken(ctx context.Context, tok string) (*Session, error) {
	sess := &Session{}
	err := s.DB.QueryRow(ctx, `select user_id, org_id::text, csrf_token, expires_at
		from flutics.lookup_session_by_hash($1)`, auth.HashToken(tok)).Scan(&sess.UserID, &sess.OrgID, &sess.CSRF, &sess.ExpiresAt)
	if err != nil {
		return nil, ErrNotFound
	}
	return sess, nil
}

func (s *Service) DeleteSession(ctx context.Context, tok string) {
	s.DB.Exec(ctx, `delete from flutics.sessions where id_hash = $1`, auth.HashToken(tok))
}

// APIToken is API bearer-token metadata (the raw token is never stored here).
type APIToken struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind,omitempty"`
	Name        string     `json:"name"`
	Prefix      string     `json:"prefix"`
	WorkspaceID *string    `json:"workspace_id,omitempty"`
	Workspace   *string    `json:"workspace,omitempty"`
	Scopes      []string   `json:"scopes"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	UserID      string     `json:"-"`
}

// CreateAPIToken issues a hashed, scoped PAT. Scopes must be permissions or "*".
func (s *Service) CreateAPIToken(ctx context.Context, userID, wsID, name string, scopes []string, days int) (string, *APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, errf(400, "name is required")
	}
	if len(scopes) == 0 {
		return "", nil, errf(400, "at least one scope is required")
	}
	for _, sc := range scopes {
		if sc != "*" && !rbac.Valid(sc) && !ValidAgentScope(sc) {
			return "", nil, errf(400, "unknown scope %q", sc)
		}
	}
	raw := auth.NewToken("flt_pat_")
	var exp *time.Time
	if days > 0 {
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		exp = &t
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return "", nil, err
	}
	t := &APIToken{}
	err = s.DB.QueryRow(ctx, `insert into flutics.api_tokens(user_id, workspace_id, org_id, name, prefix, token_hash, scopes, expires_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8) returning id, name, prefix, workspace_id, scopes, created_at, expires_at`,
		userID, nullable(wsID), oid.String(), name, raw[:12], auth.HashToken(raw), scopes, exp).Scan(&t.ID, &t.Name, &t.Prefix, &t.WorkspaceID, &t.Scopes, &t.CreatedAt, &t.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	s.Audit(ctx, wsID, userID, "", "token.create", name, map[string]any{"scopes": scopes})
	return raw, t, nil
}

func (s *Service) ListAPITokens(ctx context.Context, userID string) ([]*APIToken, error) {
	rows, err := s.DB.Query(ctx, `select t.id, t.name, t.prefix, t.workspace_id, w.slug, t.scopes, t.created_at, t.expires_at, t.last_used_at
		from flutics.api_tokens t left join flutics.workspaces w on w.id = t.workspace_id
		where t.user_id = $1 and t.revoked_at is null order by t.created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIToken{}
	for rows.Next() {
		t := &APIToken{}
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.WorkspaceID, &t.Workspace, &t.Scopes, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) RevokeAPIToken(ctx context.Context, userID, id string) error {
	var wsID *string
	var name string
	err := s.DB.QueryRow(ctx, `select workspace_id, name from flutics.api_tokens where id = $1 and user_id = $2 and revoked_at is null`, id, userID).
		Scan(&wsID, &name)
	if err != nil {
		if noRows(err) {
			return ErrNotFound
		}
		return err
	}
	tag, err := s.DB.Exec(ctx, `update flutics.api_tokens set revoked_at = now() where id = $1 and user_id = $2 and revoked_at is null`, id, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err == nil {
		ws := ""
		if wsID != nil {
			ws = *wsID
		}
		s.Audit(ctx, ws, userID, "", "token.revoke", name, nil)
	}
	return err
}

// RevokeAPITokenByRaw invalidates the bearer token used on this request (CLI logout).
func (s *Service) RevokeAPITokenByRaw(ctx context.Context, raw string) error {
	tag, err := s.DB.Exec(ctx, `update flutics.api_tokens set revoked_at = now() where token_hash = $1 and revoked_at is null`, auth.HashToken(raw))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// APITokenByRaw resolves a bearer PAT.
func (s *Service) APITokenByRaw(ctx context.Context, raw string) (*APIToken, error) {
	t := &APIToken{}
	err := s.DB.QueryRow(ctx, `select t.id, coalesce(t.user_id::text, ''), t.name, t.prefix, t.workspace_id, t.scopes, t.created_at, t.expires_at, t.kind
		from flutics.api_tokens t left join flutics.users u on u.id = t.user_id
		where t.token_hash = $1 and t.revoked_at is null and (t.expires_at is null or t.expires_at > now())
		  and ((t.kind = 'personal' and u.status = 'active') or t.kind = 'service')`,
		auth.HashToken(raw)).Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.WorkspaceID, &t.Scopes, &t.CreatedAt, &t.ExpiresAt, &t.Kind)
	if err != nil {
		return nil, ErrNotFound
	}
	s.DB.Exec(ctx, `update flutics.api_tokens set last_used_at = now() where id = $1`, t.ID)
	return t, nil
}

// CreateServiceToken issues a service token with explicit permissions. An empty
// wsID makes it an instance token: it is not bound to one workspace and acts on
// any workspace with its stored scopes, so one CI token covers every environment.
func (s *Service) CreateServiceToken(ctx context.Context, wsID, actorID, name string, scopes []string) (string, *APIToken, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, errf(400, "name is required")
	}
	if len(scopes) == 0 {
		return "", nil, errf(400, "at least one scope is required")
	}
	clean := make([]string, 0, len(scopes))
	seen := map[string]bool{}
	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)
		if !rbac.ValidScope(scope) {
			return "", nil, errf(400, "unknown service token scope %q", scope)
		}
		// instance:admin grants instance scope, which a workspace-bound token
		// must never hold: it would escape its own tenant.
		if scope == rbac.InstanceAdmin && wsID != "" {
			return "", nil, errf(400, "instance:admin is only valid on an instance service token")
		}
		if !seen[scope] {
			clean = append(clean, scope)
			seen[scope] = true
		}
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return "", nil, err
	}
	raw := auth.NewToken("flt_svc_")
	t := &APIToken{Kind: "service"}
	err = s.DB.QueryRow(ctx, `insert into flutics.api_tokens(user_id, workspace_id, org_id, name, prefix, token_hash, scopes, kind, created_by)
		values (null,$1,$2,$3,$4,$5,$6,'service',$7)
		returning id, name, prefix, workspace_id, scopes, created_at, expires_at`,
		nullable(wsID), oid.String(), name, raw[:12], auth.HashToken(raw), clean, nullable(actorID)).Scan(&t.ID, &t.Name, &t.Prefix, &t.WorkspaceID, &t.Scopes, &t.CreatedAt, &t.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	s.Audit(ctx, wsID, actorID, "", "service_token.create", name, map[string]any{"scopes": clean, "token_id": t.ID})
	return raw, t, nil
}

func (s *Service) ListServiceTokens(ctx context.Context, wsID string) ([]*APIToken, error) {
	rows, err := s.DB.Query(ctx, `select id, name, prefix, workspace_id, scopes, created_at, expires_at, last_used_at
		from flutics.api_tokens where workspace_id is not distinct from $1 and kind = 'service' and revoked_at is null order by created_at desc`, nullable(wsID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*APIToken{}
	for rows.Next() {
		t := &APIToken{Kind: "service"}
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.WorkspaceID, &t.Scopes, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) RevokeServiceToken(ctx context.Context, wsID, actorID, id string) error {
	var name string
	err := s.DB.QueryRow(ctx, `update flutics.api_tokens set revoked_at = now()
		where id = $1 and workspace_id is not distinct from $2 and kind = 'service' and revoked_at is null returning name`, id, nullable(wsID)).Scan(&name)
	if err != nil {
		if noRows(err) {
			return ErrNotFound
		}
		return err
	}
	s.Audit(ctx, wsID, actorID, "", "service_token.revoke", name, map[string]any{"token_id": id})
	return nil
}

// ---- SCIM tokens ----

type SCIMToken struct {
	ID         string     `json:"id"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// wsScope turns a workspace id into the nullable column value: "" is the
// instance scope, stored as NULL so one set of rows serves every workspace.
func wsScope(wsID string) any { return nullable(wsID) }

func (s *Service) CreateSCIMToken(ctx context.Context, wsID, by string, expiresInDays int) (string, error) {
	if err := validateSCIMExpiresInDays(expiresInDays); err != nil {
		return "", err
	}
	raw := auth.NewToken("flt_scim_")
	var exp *time.Time
	if expiresInDays > 0 {
		t := time.Now().Add(time.Duration(expiresInDays) * 24 * time.Hour)
		exp = &t
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return "", err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.scim_tokens(org_id, workspace_id, prefix, token_hash, created_by, expires_at) values ($1,$2,$3,$4,$5,$6)`,
		oid.String(), wsScope(wsID), raw[:13], auth.HashToken(raw), nullable(by), exp)
	if err == nil {
		s.Audit(ctx, wsID, by, "", "scim.token.create", "", nil)
	}
	return raw, err
}

func (s *Service) ListSCIMTokens(ctx context.Context, wsID string) ([]SCIMToken, error) {
	rows, err := s.DB.Query(ctx, `select id, prefix, created_at, last_used_at, expires_at from flutics.scim_tokens
		where workspace_id is not distinct from $1 and revoked_at is null order by created_at desc`, wsScope(wsID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SCIMToken{}
	for rows.Next() {
		var t SCIMToken
		rows.Scan(&t.ID, &t.Prefix, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt)
		out = append(out, t)
	}
	return out, nil
}

func (s *Service) RevokeSCIMToken(ctx context.Context, wsID, id string) error {
	_, err := s.DB.Exec(ctx, `update flutics.scim_tokens set revoked_at = now() where id = $1 and workspace_id is not distinct from $2`, id, wsScope(wsID))
	return err
}

// SCIMWorkspace resolves a SCIM bearer token to its workspace. An empty result
// is an instance token: it provisions people and groups for every workspace.
func (s *Service) SCIMWorkspace(ctx context.Context, raw string) (string, error) {
	var ws string
	err := s.DB.QueryRow(ctx, `update flutics.scim_tokens set last_used_at = now() where token_hash = $1 and revoked_at is null
		and (expires_at is null or expires_at > now()) returning coalesce(workspace_id::text, '')`, auth.HashToken(raw)).Scan(&ws)
	if err != nil {
		return "", ErrNotFound
	}
	return ws, nil
}

func validateSCIMExpiresInDays(days int) error {
	if days == 0 {
		return nil
	}
	if days < 0 {
		return errf(400, "expires_in_days must be zero or positive")
	}
	if days > 3650 {
		return errf(400, "expires_in_days must be at most 3650")
	}
	return nil
}

// ---- IdP config ----

type IdPConfig struct {
	WorkspaceID     string             `json:"-"`
	Kind            string             `json:"kind"`
	Issuer          string             `json:"issuer"`
	ClientID        string             `json:"client_id"`
	ClientSecret    string             `json:"client_secret,omitempty"` // write-only
	HasSecret       bool               `json:"has_secret"`
	Enabled         bool               `json:"enabled"`
	JIT             bool               `json:"jit"`
	RequireSSO      bool               `json:"require_sso"`
	GroupsClaim     string             `json:"groups_claim"`
	SSOEmailDomains SSOEmailDomainList `json:"sso_email_domains"`
	Global          bool               `json:"global,omitempty"`
	Instance        bool               `json:"instance,omitempty"`
}

// GetIdP returns the OIDC config for a scope: "" is the instance provider that
// serves every workspace, otherwise the workspace's own row. Falling back to
// FLUTICS_OIDC_* keeps deployments that never stored a provider working.
func (s *Service) GetIdP(ctx context.Context, wsID string, withSecret bool) (*IdPConfig, error) {
	c := &IdPConfig{WorkspaceID: wsID, Kind: "oidc", Instance: wsID == ""}
	var enc []byte
	err := s.DB.QueryRow(ctx, `select issuer, client_id, client_secret_enc, enabled, jit, require_sso, groups_claim
		from flutics.idp_configs where workspace_id is not distinct from $1`, wsScope(wsID)).
		Scan(&c.Issuer, &c.ClientID, &enc, &c.Enabled, &c.JIT, &c.RequireSSO, &c.GroupsClaim)
	if noRows(err) {
		if !s.Cfg.Cell.Mode && s.Cfg.OIDCIssuer != "" {
			return &IdPConfig{WorkspaceID: wsID, Kind: "oidc", Issuer: s.Cfg.OIDCIssuer, ClientID: s.Cfg.OIDCClientID, ClientSecret: secretIf(withSecret, s.Cfg.OIDCClientSecret),
				HasSecret: s.Cfg.OIDCClientSecret != "", Enabled: true, Global: true, Instance: wsID == ""}, nil
		}
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	c.SSOEmailDomains, err = s.listSSOEmailDomains(ctx, wsID)
	if err != nil {
		return nil, err
	}
	c.HasSecret = len(enc) > 0
	if withSecret && len(enc) > 0 {
		p, err := s.openOrgEnc(ctx, enc)
		if err != nil {
			return nil, err
		}
		c.ClientSecret = string(p)
	}
	return c, nil
}

func secretIf(b bool, s string) string {
	if b {
		return s
	}
	return ""
}

func (s *Service) PutIdP(ctx context.Context, wsID string, c *IdPConfig) error {
	if c.Enabled && !idpIssuerAllowed(s.Cfg.Env, c.Issuer) {
		return errf(400, "issuer must be an https URL")
	}
	domains, err := ParseSSOEmailDomains(c.SSOEmailDomains)
	if err != nil {
		return err
	}
	var enc []byte
	if c.ClientSecret != "" {
		if enc, err = s.sealOrgEnc(ctx, []byte(c.ClientSecret)); err != nil {
			return err
		}
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The instance row has no workspace_id, so it cannot use the unique
	// constraint as its conflict target; update-or-insert explicitly.
	tag, err := tx.Exec(ctx, `update flutics.idp_configs set issuer = $2, client_id = $3,
		  client_secret_enc = coalesce($4, client_secret_enc), enabled = $5, jit = $6,
		  require_sso = $7, groups_claim = $8, updated_at = now()
		where workspace_id is not distinct from $1`,
		wsScope(wsID), strings.TrimRight(c.Issuer, "/"), c.ClientID, enc, c.Enabled, c.JIT, c.RequireSSO, strings.TrimSpace(c.GroupsClaim))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		oid, err := s.OrgID(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into flutics.idp_configs(org_id, workspace_id, issuer, client_id, client_secret_enc, enabled, jit, require_sso, groups_claim)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			oid.String(), wsScope(wsID), strings.TrimRight(c.Issuer, "/"), c.ClientID, enc, c.Enabled, c.JIT, c.RequireSSO, strings.TrimSpace(c.GroupsClaim)); err != nil {
			return err
		}
	}
	if err := s.replaceSSOEmailDomains(ctx, tx, wsID, domains); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func idpIssuerAllowed(env, iss string) bool {
	u, err := url.Parse(strings.TrimSpace(iss))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme == "http" && !config.IsProduction(env) {
		return host == "localhost" || host == "127.0.0.1" || host == "::1"
	}
	return false
}

func (s *Service) listSSOEmailDomains(ctx context.Context, wsID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select domain from flutics.workspace_sso_domains where workspace_id is not distinct from $1 order by domain`, wsScope(wsID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetSSOEmailDomains replaces the scope's discovery domains without touching
// the provider row, so a domains-only document cannot shadow FLUTICS_OIDC_*.
func (s *Service) SetSSOEmailDomains(ctx context.Context, wsID string, domains []string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.replaceSSOEmailDomains(ctx, tx, wsID, domains); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// replaceSSOEmailDomains makes the scope's domains exactly this list. A domain
// still belongs to one scope at a time: an instance domain cannot also point at
// one workspace, and vice versa.
func (s *Service) replaceSSOEmailDomains(ctx context.Context, tx pgx.Tx, wsID string, domains []string) error {
	for _, d := range domains {
		var other string
		err := tx.QueryRow(ctx, `select coalesce(workspace_id::text, '') from flutics.workspace_sso_domains where domain = $1`, d).Scan(&other)
		if err == nil && other != wsID {
			return errf(409, "domain %q is already used by another scope", d)
		}
		if err != nil && !noRows(err) {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `delete from flutics.workspace_sso_domains where workspace_id is not distinct from $1`, wsScope(wsID)); err != nil {
		return err
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if _, err := tx.Exec(ctx, `insert into flutics.workspace_sso_domains(org_id, domain, workspace_id) values ($1,$2,$3)`, oid.String(), d, wsScope(wsID)); err != nil {
			return err
		}
	}
	return nil
}

// DiscoverSSOByDomain returns workspace slug and whether password sign-in is allowed when SSO is configured for domain.
func (s *Service) DiscoverSSOByDomain(ctx context.Context, domain string) (slug string, passwordOK bool, found bool, err error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" {
		return "", true, false, nil
	}
	var requireSSO bool
	var wsSlug string
	err = s.DB.QueryRow(ctx, `select coalesce(w.slug, ''), c.require_sso
		from flutics.workspace_sso_domains d
		join flutics.idp_configs c on c.workspace_id is not distinct from d.workspace_id
		left join flutics.workspaces w on w.id = d.workspace_id
		where d.domain = $1 and c.enabled`, domain).Scan(&wsSlug, &requireSSO)
	if noRows(err) {
		return "", true, false, nil
	}
	if err != nil {
		return "", true, false, err
	}
	if wsSlug == "" {
		// An instance provider serves every workspace, so there is no single
		// workspace to send the browser to.
		return InstanceSSOSlug, !requireSSO, true, nil
	}
	return wsSlug, !requireSSO, true, nil
}

// InstanceSSOSlug is the path segment of the instance-wide sign-in URL
// (/sso/_/login), the same one FLUTICS_OIDC_* deployments already used.
const InstanceSSOSlug = "_"

// ---- prefs & layout ----

type Prefs struct {
	Theme            string  `json:"theme"`
	DefaultWorkspace *string `json:"default_workspace,omitempty"`
	NotifyMentions   string  `json:"notify_mentions"` // in_app | email | off
	Locale           string  `json:"locale"`          // "" follows the browser
}

func (s *Service) GetPrefs(ctx context.Context, userID string) *Prefs {
	p := &Prefs{Theme: "system", NotifyMentions: "in_app"}
	s.DB.QueryRow(ctx, `select p.theme, w.slug, p.notify_mentions, p.locale from flutics.user_prefs p left join flutics.workspaces w on w.id = p.default_workspace_id where p.user_id = $1`, userID).Scan(&p.Theme, &p.DefaultWorkspace, &p.NotifyMentions, &p.Locale)
	return p
}

// PutNotifyMentions sets how @mentions reach the user: in the inbox only, in the
// inbox and by email, or not at all.
func (s *Service) PutNotifyMentions(ctx context.Context, userID, mode string) error {
	if mode != "in_app" && mode != "email" && mode != "off" {
		return errf(400, "notify_mentions must be in_app, email or off")
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.user_prefs(user_id, org_id, notify_mentions)
		select $1, u.org_id, $2 from flutics.users u where u.id = $1
		on conflict (user_id) do update set notify_mentions = excluded.notify_mentions, updated_at = now()`, userID, mode)
	return err
}

func (s *Service) PutPrefs(ctx context.Context, userID string, theme string, defaultWS *string, locale *string) error {
	if theme != "light" && theme != "dark" && theme != "system" {
		return errf(400, "theme must be light, dark or system")
	}
	if locale != nil && *locale != "" && *locale != "en" && *locale != "pt-BR" {
		return errf(400, "locale must be en, pt-BR or empty")
	}
	var wsID any
	if defaultWS != nil && *defaultWS != "" {
		w, err := s.GetWorkspace(ctx, *defaultWS)
		if err != nil || !s.IsMember(ctx, w.ID, userID) {
			return errf(400, "unknown workspace")
		}
		wsID = w.ID
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.user_prefs(user_id, org_id, theme, default_workspace_id, locale)
		select $1, u.org_id, $2, $3, coalesce($4, '') from flutics.users u where u.id = $1
		on conflict (user_id) do update set theme = excluded.theme, default_workspace_id = coalesce(excluded.default_workspace_id, flutics.user_prefs.default_workspace_id), locale = coalesce($4, flutics.user_prefs.locale), updated_at = now()`, userID, theme, wsID, locale)
	return err
}

// SidebarItem is a favorite in the customizable sidebar.
type SidebarItem struct {
	Type  string `json:"type"` // app | page
	Ref   string `json:"ref"`  // app slug or page key
	Label string `json:"label,omitempty"`
}

// Layout is the per-user, per-workspace shell state.
type Layout struct {
	Sidebar []SidebarItem `json:"sidebar"`
	Tabs    []string      `json:"tabs"`
	Custom  bool          `json:"custom"`
}

func (s *Service) GetLayout(ctx context.Context, userID, wsID string) *Layout {
	l := &Layout{Sidebar: []SidebarItem{}, Tabs: []string{}}
	var sb, tabs []byte
	err := s.DB.QueryRow(ctx, `select sidebar, tabs from flutics.user_layout where user_id = $1 and workspace_id = $2`, userID, wsID).Scan(&sb, &tabs)
	if err == nil {
		if sb != nil {
			json.Unmarshal(sb, &l.Sidebar)
			l.Custom = true
		}
		json.Unmarshal(tabs, &l.Tabs)
	}
	return l
}

// pageKeys must list every page the shell can put in the sidebar. A missing key
// rejects the whole layout save with 400, which silently loses the user's other
// favorites too ("shared with me" was missing, so favorites stopped persisting).
// "connections" is kept after the Connections page moved into Settings so
// layouts saved before the move still validate (the shell hides stale entries).
var pageKeys = map[string]bool{
	"home": true, "catalog": true, "shared": true, "connections": true,
	"data": true, "users": true, "external-users": true, "groups": true,
	"roles": true, "events": true, "audit": true, "settings": true,
}

func (s *Service) PutSidebar(ctx context.Context, userID, wsID string, items []SidebarItem) error {
	if len(items) > 30 {
		return errf(400, "too many sidebar items")
	}
	for _, it := range items {
		if (it.Type != "app" && it.Type != "page") || it.Ref == "" || len(it.Ref) > 60 || len(it.Label) > 60 {
			return errf(400, "invalid sidebar item")
		}
		if it.Type == "page" && !pageKeys[it.Ref] {
			return errf(400, "unknown page %q", it.Ref)
		}
	}
	b, _ := json.Marshal(items)
	_, err := s.DB.Exec(ctx, `insert into flutics.user_layout(user_id, workspace_id, org_id, sidebar)
		select $1, $2, w.org_id, $3 from flutics.workspaces w where w.id = $2
		on conflict (user_id, workspace_id) do update set sidebar = excluded.sidebar, updated_at = now()`, userID, wsID, b)
	return err
}

func (s *Service) PutTabs(ctx context.Context, userID, wsID string, tabs []string) error {
	if len(tabs) > 20 {
		return errf(400, "too many tabs")
	}
	b, _ := json.Marshal(tabs)
	_, err := s.DB.Exec(ctx, `insert into flutics.user_layout(user_id, workspace_id, org_id, tabs)
		select $1, $2, w.org_id, $3 from flutics.workspaces w where w.id = $2
		on conflict (user_id, workspace_id) do update set tabs = excluded.tabs, updated_at = now()`, userID, wsID, b)
	return err
}
