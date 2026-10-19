package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/rbac"
)

const SettingOAuth = "oauth"

// MCPOAuthScopes are the OAuth scopes exposed for remote MCP clients.
var MCPOAuthScopes = []string{
	rbac.AppsRead, rbac.AppsCreate, rbac.AppsUpdate, rbac.AppsExecute,
}

// DefaultMCPOAuthScopes is used when the client omits the scope parameter.
var DefaultMCPOAuthScopes = MCPOAuthScopes

const (
	oauthAccessPrefix  = "mdw_oat_"
	oauthRefreshPrefix = "mdw_ort_"
	oauthAccessTTL     = time.Hour
	oauthRefreshTTL    = 30 * 24 * time.Hour
	oauthCodeTTL       = 5 * time.Minute
)

// OAuthClient is a registered OAuth client (RFC 7591 / manual).
type OAuthClient struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	RedirectURIs            []string  `json:"redirect_uris"`
	TokenEndpointAuthMethod string    `json:"token_endpoint_auth_method"`
	Disabled                bool      `json:"disabled"`
	Manual                  bool      `json:"manual"`
	HasSecret               bool      `json:"has_secret"`
	CreatedAt               time.Time `json:"created_at"`
}

// OAuthGrant is a user consent record for a client.
type OAuthGrant struct {
	ID          string    `json:"id"`
	ClientID    string    `json:"client_id"`
	ClientName  string    `json:"client_name,omitempty"`
	WorkspaceID *string   `json:"workspace_id,omitempty"`
	Workspace   *string   `json:"workspace,omitempty"`
	Scopes      []string  `json:"scopes"`
	CreatedAt   time.Time `json:"created_at"`
}

// OAuthAccessToken metadata (bearer token is opaque).
type OAuthAccessToken struct {
	ID          string
	UserID      string
	ClientID    string
	GrantID     string
	WorkspaceID *string
	Scopes      []string
	Resource    string
	Prefix      string
}

// OAuthConfig holds instance-level OAuth settings.
type OAuthConfig struct {
	DCREnabled bool `json:"dcr_enabled"`
}

// OAuthConfig returns instance OAuth settings.
func (s *Service) OAuthConfig(ctx context.Context) OAuthConfig {
	return s.oauthConfig(ctx)
}

func (s *Service) oauthConfig(ctx context.Context) OAuthConfig {
	c := OAuthConfig{DCREnabled: true}
	var cfg map[string]any
	err := s.DB.QueryRow(ctx, `select config from meadow.instance_settings where key = $1`, SettingOAuth).Scan(&cfg)
	if err != nil || cfg == nil {
		return c
	}
	if v, ok := cfg["dcr_enabled"].(bool); ok {
		c.DCREnabled = v
	}
	return c
}

func (s *Service) PutOAuthConfig(ctx context.Context, by string, c OAuthConfig) error {
	cfg := map[string]any{"dcr_enabled": c.DCREnabled}
	_, err := s.DB.Exec(ctx, `insert into meadow.instance_settings(key, config, secrets_enc, updated_by, updated_at)
		values ($1,$2,'', $3, now())
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`,
		SettingOAuth, cfg, nullable(by))
	return err
}

// NormalizeOAuthScopes validates MCP OAuth scope strings.
func NormalizeOAuthScopes(in []string) ([]string, error) {
	if len(in) == 0 {
		return append([]string(nil), DefaultMCPOAuthScopes...), nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range in {
		for _, p := range strings.Fields(strings.ReplaceAll(raw, ",", " ")) {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if !rbac.Valid(p) || !mcpOAuthScope(p) {
				return nil, errf(400, "unsupported scope %q", p)
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, errf(400, "no valid scopes")
	}
	return out, nil
}

func mcpOAuthScope(p string) bool {
	for _, x := range MCPOAuthScopes {
		if x == p {
			return true
		}
	}
	return false
}

func scopesSubset(have, want []string) bool {
	set := map[string]bool{}
	for _, h := range have {
		set[h] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

// ValidRedirectURI checks redirect URIs for OAuth clients.
func ValidRedirectURI(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" && u.Host != "" {
		return true
	}
	if u.Scheme == "http" {
		h := strings.ToLower(u.Hostname())
		return h == "localhost" || h == "127.0.0.1"
	}
	return false
}

// RegisterOAuthClient dynamic client registration (RFC 7591).
func (s *Service) RegisterOAuthClient(ctx context.Context, name string, redirectURIs []string, authMethod string) (*OAuthClient, string, error) {
	if !s.oauthConfig(ctx).DCREnabled {
		return nil, "", errf(403, "dynamic client registration is disabled")
	}
	return s.createOAuthClient(ctx, "", name, redirectURIs, authMethod, false, "")
}

// CreateOAuthClientManual registers a client from the admin UI.
func (s *Service) CreateOAuthClientManual(ctx context.Context, id, name string, redirectURIs []string, authMethod string, secret string) (*OAuthClient, string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = events.NewID()
	}
	if len(id) > 120 {
		return nil, "", errf(400, "client id too long")
	}
	return s.createOAuthClient(ctx, id, name, redirectURIs, authMethod, true, secret)
}

func (s *Service) createOAuthClient(ctx context.Context, id, name string, redirectURIs []string, authMethod string, manual bool, secret string) (*OAuthClient, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "MCP client"
	}
	if authMethod == "" {
		authMethod = "none"
	}
	if authMethod != "none" && authMethod != "client_secret_post" && authMethod != "client_secret_basic" {
		return nil, "", errf(400, "invalid token_endpoint_auth_method")
	}
	if len(redirectURIs) == 0 {
		return nil, "", errf(400, "redirect_uris is required")
	}
	for _, u := range redirectURIs {
		if !ValidRedirectURI(u) {
			return nil, "", errf(400, "invalid redirect_uri %q", u)
		}
	}
	var secretHash []byte
	rawSecret := ""
	if authMethod != "none" {
		if secret == "" {
			rawSecret = auth.NewToken("mdw_ocs_")
		} else {
			rawSecret = secret
		}
		secretHash = auth.HashToken(rawSecret)
	}
	if id == "" {
		id = events.NewID()
	}
	c := &OAuthClient{}
	err := s.DB.QueryRow(ctx, `insert into meadow.oauth_clients(id, name, redirect_uris, token_endpoint_auth_method, secret_hash, manual)
		values ($1,$2,$3,$4,$5,$6) returning id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at`,
		id, name, redirectURIs, authMethod, secretHash, manual).Scan(
		&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	s.Audit(ctx, "", "", "", "oauth.client.register", c.ID, map[string]any{"manual": manual, "name": name})
	return c, rawSecret, nil
}

func (s *Service) ListOAuthClients(ctx context.Context) ([]OAuthClient, error) {
	rows, err := s.DB.Query(ctx, `select id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at
		from meadow.oauth_clients order by created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthClient{}
	for rows.Next() {
		var c OAuthClient
		if err := rows.Scan(&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) GetOAuthClient(ctx context.Context, id string) (*OAuthClient, error) {
	c := &OAuthClient{}
	err := s.DB.QueryRow(ctx, `select id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at
		from meadow.oauth_clients where id = $1`, id).Scan(
		&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt)
	if err != nil {
		return nil, ErrNotFound
	}
	return c, nil
}

func (s *Service) SetOAuthClientDisabled(ctx context.Context, id string, disabled bool) error {
	tag, err := s.DB.Exec(ctx, `update meadow.oauth_clients set disabled = $2 where id = $1`, id, disabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Service) DeleteOAuthClient(ctx context.Context, id string) error {
	tag, err := s.DB.Exec(ctx, `delete from meadow.oauth_clients where id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Service) OAuthClientSecretOK(ctx context.Context, id, secret string) bool {
	var hash []byte
	err := s.DB.QueryRow(ctx, `select secret_hash from meadow.oauth_clients where id = $1 and not disabled`, id).Scan(&hash)
	if err != nil || len(hash) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(hash, auth.HashToken(secret)) == 1
}

func (s *Service) OAuthRedirectOK(ctx context.Context, clientID, redirect string) bool {
	c, err := s.GetOAuthClient(ctx, clientID)
	if err != nil || c.Disabled {
		return false
	}
	for _, u := range c.RedirectURIs {
		if u == redirect {
			return true
		}
	}
	return false
}

func (s *Service) GetOAuthGrant(ctx context.Context, userID, clientID string) (*OAuthGrant, error) {
	g := &OAuthGrant{ClientID: clientID}
	err := s.DB.QueryRow(ctx, `select g.id, g.workspace_id, w.slug, g.scopes, g.created_at, c.name
		from meadow.oauth_grants g join meadow.oauth_clients c on c.id = g.client_id
		left join meadow.workspaces w on w.id = g.workspace_id
		where g.user_id = $1 and g.client_id = $2 and g.revoked_at is null`, userID, clientID).Scan(
		&g.ID, &g.WorkspaceID, &g.Workspace, &g.Scopes, &g.CreatedAt, &g.ClientName)
	if err != nil {
		return nil, ErrNotFound
	}
	return g, nil
}

func (s *Service) ListOAuthGrants(ctx context.Context, userID string) ([]OAuthGrant, error) {
	rows, err := s.DB.Query(ctx, `select g.id, g.client_id, c.name, g.workspace_id, w.slug, g.scopes, g.created_at
		from meadow.oauth_grants g join meadow.oauth_clients c on c.id = g.client_id
		left join meadow.workspaces w on w.id = g.workspace_id
		where g.user_id = $1 and g.revoked_at is null order by g.created_at desc`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthGrant{}
	for rows.Next() {
		var g OAuthGrant
		if err := rows.Scan(&g.ID, &g.ClientID, &g.ClientName, &g.WorkspaceID, &g.Workspace, &g.Scopes, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Service) UpsertOAuthGrant(ctx context.Context, userID, clientID, workspaceID string, scopes []string) (string, error) {
	scopes, err := NormalizeOAuthScopes(scopes)
	if err != nil {
		return "", err
	}
	var ws any
	if workspaceID != "" {
		ws = workspaceID
	}
	var id string
	err = s.DB.QueryRow(ctx, `insert into meadow.oauth_grants(user_id, client_id, workspace_id, scopes)
		values ($1,$2,$3,$4)
		on conflict (user_id, client_id) do update set workspace_id = excluded.workspace_id, scopes = excluded.scopes, revoked_at = null
		returning id`, userID, clientID, ws, scopes).Scan(&id)
	if err != nil {
		return "", err
	}
	s.Audit(ctx, workspaceID, userID, "", "oauth.consent", clientID, map[string]any{"scopes": scopes})
	return id, nil
}

func (s *Service) RevokeOAuthGrant(ctx context.Context, userID, grantID string) error {
	var clientID string
	err := s.DB.QueryRow(ctx, `select client_id from meadow.oauth_grants where id = $1 and user_id = $2 and revoked_at is null`, grantID, userID).Scan(&clientID)
	if err != nil {
		return ErrNotFound
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `update meadow.oauth_grants set revoked_at = now() where id = $1`, grantID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update meadow.oauth_access_tokens set revoked_at = now() where grant_id = $1 and revoked_at is null`, grantID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update meadow.oauth_refresh_tokens set revoked_at = now() where grant_id = $1 and revoked_at is null`, grantID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Audit(ctx, "", userID, "", "oauth.grant.revoke", clientID, nil)
	return nil
}

type OAuthAuthCodeInput struct {
	ClientID      string
	RedirectURI   string
	Scopes        []string
	Resource      string
	CodeChallenge string
	UserID        string
	WorkspaceID   string
}

// IssueOAuthAuthCode stores a one-time authorization code.
func (s *Service) IssueOAuthAuthCode(ctx context.Context, grantID string, in OAuthAuthCodeInput) (string, error) {
	scopes, err := NormalizeOAuthScopes(in.Scopes)
	if err != nil {
		return "", err
	}
	if !s.OAuthRedirectOK(ctx, in.ClientID, in.RedirectURI) {
		return "", errf(400, "invalid redirect_uri")
	}
	raw := auth.NewToken("mdw_oac_")
	exp := time.Now().Add(oauthCodeTTL)
	var ws any
	if in.WorkspaceID != "" {
		ws = in.WorkspaceID
	}
	_, err = s.DB.Exec(ctx, `insert into meadow.oauth_authorization_codes(code_hash, client_id, grant_id, user_id, redirect_uri, scopes, resource, workspace_id, code_challenge, expires_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		auth.HashToken(raw), in.ClientID, grantID, in.UserID, in.RedirectURI, scopes, in.Resource, ws, in.CodeChallenge, exp)
	if err != nil {
		return "", err
	}
	return raw, nil
}

type OAuthCodeRedemption struct {
	GrantID     string
	UserID      string
	ClientID    string
	RedirectURI string
	Scopes      []string
	Resource    string
	WorkspaceID *string
}

// RedeemOAuthAuthCode validates PKCE and marks the code used.
func (s *Service) RedeemOAuthAuthCode(ctx context.Context, code, clientID, redirectURI, verifier string) (*OAuthCodeRedemption, error) {
	h := auth.HashToken(code)
	var red OAuthCodeRedemption
	var challenge string
	var used *time.Time
	var exp time.Time
	var ws *string
	err := s.DB.QueryRow(ctx, `select grant_id, user_id, client_id, redirect_uri, scopes, resource, code_challenge, used_at, expires_at, workspace_id
		from meadow.oauth_authorization_codes where code_hash = $1`, h).Scan(
		&red.GrantID, &red.UserID, &red.ClientID, &red.RedirectURI, &red.Scopes, &red.Resource, &challenge, &used, &exp, &ws)
	if err != nil {
		return nil, errf(400, "invalid authorization code")
	}
	if used != nil || time.Now().After(exp) {
		return nil, errf(400, "authorization code expired or already used")
	}
	if red.ClientID != clientID || red.RedirectURI != redirectURI {
		return nil, errf(400, "authorization code mismatch")
	}
	if !verifyPKCE(verifier, challenge) {
		return nil, errf(400, "invalid code_verifier")
	}
	tag, err := s.DB.Exec(ctx, `update meadow.oauth_authorization_codes set used_at = now() where code_hash = $1 and used_at is null`, h)
	if err != nil || tag.RowsAffected() == 0 {
		return nil, errf(400, "authorization code already used")
	}
	red.WorkspaceID = ws
	s.Audit(ctx, "", red.UserID, "", "oauth.code.redeem", clientID, map[string]any{"grant_id": red.GrantID})
	return &red, nil
}

func verifyPKCE(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return got == challenge
}

type OAuthTokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	Scope        string
}

// IssueOAuthTokensFromCode mints access + refresh tokens after code exchange.
func (s *Service) IssueOAuthTokensFromCode(ctx context.Context, red *OAuthCodeRedemption) (*OAuthTokenPair, error) {
	return s.mintOAuthTokens(ctx, red.GrantID, red.UserID, red.ClientID, red.Scopes, red.Resource, red.WorkspaceID, events.NewID())
}

// IssueOAuthTokensFromRefresh rotates refresh tokens.
func (s *Service) IssueOAuthTokensFromRefresh(ctx context.Context, rawRefresh, clientID string) (*OAuthTokenPair, error) {
	h := auth.HashToken(rawRefresh)
	var grantID, userID, familyID string
	var scopes []string
	var resource string
	var ws *string
	var revoked *time.Time
	var exp time.Time
	err := s.DB.QueryRow(ctx, `select grant_id, user_id, family_id, scopes, resource, workspace_id, revoked_at, expires_at
		from meadow.oauth_refresh_tokens where token_hash = $1 and client_id = $2`, h, clientID).Scan(
		&grantID, &userID, &familyID, &scopes, &resource, &ws, &revoked, &exp)
	if err != nil {
		return nil, errf(400, "invalid refresh token")
	}
	if revoked != nil {
		s.revokeOAuthTokenFamily(ctx, familyID)
		return nil, errf(400, "refresh token reuse detected")
	}
	if time.Now().After(exp) {
		return nil, errf(400, "refresh token expired")
	}
	tag, err := s.DB.Exec(ctx, `update meadow.oauth_refresh_tokens set revoked_at = now() where token_hash = $1 and revoked_at is null`, h)
	if err != nil || tag.RowsAffected() == 0 {
		s.revokeOAuthTokenFamily(ctx, familyID)
		return nil, errf(400, "refresh token reuse detected")
	}
	return s.mintOAuthTokens(ctx, grantID, userID, clientID, scopes, resource, ws, familyID)
}

func (s *Service) revokeOAuthTokenFamily(ctx context.Context, familyID string) {
	s.DB.Exec(ctx, `update meadow.oauth_refresh_tokens set revoked_at = now() where family_id = $1::uuid and revoked_at is null`, familyID)
	var grantIDs []string
	rows, _ := s.DB.Query(ctx, `select distinct grant_id::text from meadow.oauth_refresh_tokens where family_id = $1::uuid`, familyID)
	for rows != nil && rows.Next() {
		var g string
		rows.Scan(&g)
		grantIDs = append(grantIDs, g)
	}
	if rows != nil {
		rows.Close()
	}
	for _, g := range grantIDs {
		s.DB.Exec(ctx, `update meadow.oauth_access_tokens set revoked_at = now() where grant_id = $1::uuid and revoked_at is null`, g)
	}
}

func (s *Service) mintOAuthTokens(ctx context.Context, grantID, userID, clientID string, scopes []string, resource string, ws *string, familyID string) (*OAuthTokenPair, error) {
	if familyID == "" {
		familyID = events.NewID()
	}
	accessRaw := auth.NewToken(oauthAccessPrefix)
	refreshRaw := auth.NewToken(oauthRefreshPrefix)
	accessExp := time.Now().Add(oauthAccessTTL)
	refreshExp := time.Now().Add(oauthRefreshTTL)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `insert into meadow.oauth_access_tokens(token_hash, prefix, grant_id, client_id, user_id, scopes, resource, workspace_id, expires_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		auth.HashToken(accessRaw), accessRaw[:12], grantID, clientID, userID, scopes, resource, ws, accessExp)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `insert into meadow.oauth_refresh_tokens(token_hash, family_id, grant_id, client_id, user_id, scopes, resource, workspace_id, expires_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		auth.HashToken(refreshRaw), familyID, grantID, clientID, userID, scopes, resource, ws, refreshExp)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.Audit(ctx, "", userID, "", "oauth.token.issue", clientID, map[string]any{"scopes": scopes, "resource": resource})
	return &OAuthTokenPair{
		AccessToken:  accessRaw,
		RefreshToken: refreshRaw,
		ExpiresIn:    int(oauthAccessTTL.Seconds()),
		Scope:        strings.Join(scopes, " "),
	}, nil
}

// OAuthAccessTokenByRaw resolves a bearer access token for /mcp and the API.
func (s *Service) OAuthAccessTokenByRaw(ctx context.Context, raw string, expectResource string) (*OAuthAccessToken, error) {
	if !strings.HasPrefix(raw, oauthAccessPrefix) {
		return nil, ErrNotFound
	}
	t := &OAuthAccessToken{}
	var exp time.Time
	var revoked *time.Time
	var wsID *string
	err := s.DB.QueryRow(ctx, `select t.id::text, t.user_id::text, t.client_id, t.grant_id::text, t.workspace_id::text, t.scopes, t.resource, t.prefix, t.expires_at, t.revoked_at
		from meadow.oauth_access_tokens t join meadow.users u on u.id = t.user_id
		where t.token_hash = $1 and u.status = 'active'`, auth.HashToken(raw)).Scan(
		&t.ID, &t.UserID, &t.ClientID, &t.GrantID, &wsID, &t.Scopes, &t.Resource, &t.Prefix, &exp, &revoked)
	if wsID != nil && *wsID != "" {
		t.WorkspaceID = wsID
	}
	if err != nil {
		return nil, ErrNotFound
	}
	if revoked != nil || time.Now().After(exp) {
		return nil, ErrNotFound
	}
	if expectResource != "" && t.Resource != expectResource {
		return nil, ErrNotFound
	}
	return t, nil
}

// RevokeOAuthToken RFC 7009 — access or refresh token.
func (s *Service) RevokeOAuthToken(ctx context.Context, raw, clientID string) error {
	if raw == "" {
		return nil
	}
	h := auth.HashToken(raw)
	if strings.HasPrefix(raw, oauthAccessPrefix) {
		tag, _ := s.DB.Exec(ctx, `update meadow.oauth_access_tokens set revoked_at = now() where token_hash = $1 and client_id = $2 and revoked_at is null`, h, clientID)
		if tag.RowsAffected() > 0 {
			s.Audit(ctx, "", "", "", "oauth.token.revoke", clientID, map[string]any{"kind": "access"})
		}
		return nil
	}
	if strings.HasPrefix(raw, oauthRefreshPrefix) {
		var family string
		err := s.DB.QueryRow(ctx, `select family_id::text from meadow.oauth_refresh_tokens where token_hash = $1 and client_id = $2`, h, clientID).Scan(&family)
		if err == nil {
			s.revokeOAuthTokenFamily(ctx, family)
			s.Audit(ctx, "", "", "", "oauth.token.revoke", clientID, map[string]any{"kind": "refresh"})
		}
		return nil
	}
	return nil
}
