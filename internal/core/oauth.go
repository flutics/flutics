package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

func oauthOrgID(ctx context.Context) (string, error) {
	id, ok := org.FromContext(ctx)
	if !ok {
		return "", errf(500, "org context missing")
	}
	return id.String(), nil
}

const SettingOAuth = "oauth"

func oauthErrf(status int, oauthCode string, f string, a ...any) *Error {
	return &Error{
		Status:    status,
		Code:      codeForStatus(status),
		OAuthCode: oauthCode,
		Msg:       fmt.Sprintf(f, a...),
	}
}

// MCPOAuthScopes are the OAuth scopes exposed for remote MCP clients.
var MCPOAuthScopes = []string{
	rbac.AppsRead, rbac.AppsCreate, rbac.AppsUpdate, rbac.AppsExecute,
	AgentReadScope, AgentWriteScope,
}

// DefaultMCPOAuthScopes is used when the client omits the scope parameter.
var DefaultMCPOAuthScopes = MCPOAuthScopes

// CLIOAuthScopes are requested by the flutics CLI during OAuth login.
var CLIOAuthScopes = []string{
	rbac.AppsCreate, rbac.AppsRead, rbac.AppsUpdate, rbac.AppsExecute,
	rbac.UsersCreate, rbac.UsersRead,
	rbac.WorkspacesRead,
	AgentReadScope, AgentWriteScope,
}

// OAuthScopesAllowCLIAPI reports whether an access token may call workspace APIs (not only /mcp).
func OAuthScopesAllowCLIAPI(scopes []string) bool {
	set := map[string]bool{}
	for _, s := range scopes {
		set[s] = true
	}
	return set[rbac.AppsCreate] && set[rbac.UsersRead] && set[rbac.WorkspacesRead]
}

const (
	oauthAccessPrefix       = "flt_oat_"
	oauthRefreshPrefix      = "flt_ort_"
	oauthAccessTTL          = time.Hour
	oauthRefreshTTL         = 30 * 24 * time.Hour
	oauthCodeTTL            = 5 * time.Minute
	oauthDCRClientMaxAge    = 30 * 24 * time.Hour
	maxOAuthClientNameRunes = 100
	maxOAuthRedirectURIs    = 10
	maxOAuthRedirectURILen  = 2000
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
	err := s.DB.QueryRow(ctx, `select config from flutics.instance_settings where key = $1`, SettingOAuth).Scan(&cfg)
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
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, secrets_enc, updated_by, updated_at, org_id)
		values ($1,$2,'', $3, now(), $4)
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`,
		SettingOAuth, cfg, nullable(by), oid)
	if err == nil {
		s.Audit(ctx, "", by, "", "oauth.settings.update", SettingOAuth, map[string]any{"dcr_enabled": c.DCREnabled})
	}
	return err
}

// NormalizeOAuthScopes validates OAuth scope strings for /oauth/authorize.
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
			if (!rbac.Valid(p) && !ValidAgentScope(p)) || !oauthScopeAllowed(p) {
				return nil, oauthErrf(400, "invalid_scope", "unsupported scope %q", p)
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil, oauthErrf(400, "invalid_scope", "no valid scopes")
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

func oauthScopeAllowed(p string) bool {
	if mcpOAuthScope(p) {
		return true
	}
	for _, x := range CLIOAuthScopes {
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
	if len(uri) > maxOAuthRedirectURILen {
		return false
	}
	u, err := url.Parse(uri)
	if err != nil || u.Fragment != "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" && u.Host != "" {
		return true
	}
	if u.Scheme == "http" {
		h := strings.ToLower(u.Hostname())
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return false
}

func sanitizeOAuthClientName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		if r == unicode.ReplacementChar || r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if utf8.RuneCountInString(out) > maxOAuthClientNameRunes {
		runes := []rune(out)
		out = string(runes[:maxOAuthClientNameRunes])
	}
	return out
}

func validateDCRInput(name string, redirectURIs []string, authMethod string) (string, error) {
	name = sanitizeOAuthClientName(name)
	if name == "" {
		name = "MCP client"
	}
	if len(redirectURIs) == 0 {
		return "", oauthErrf(400, "invalid_client_metadata", "redirect_uris is required")
	}
	if len(redirectURIs) > maxOAuthRedirectURIs {
		return "", oauthErrf(400, "invalid_client_metadata", "too many redirect_uris")
	}
	for _, u := range redirectURIs {
		if !ValidRedirectURI(u) {
			return "", oauthErrf(400, "invalid_redirect_uri", "invalid redirect_uri %q", u)
		}
	}
	if authMethod == "" {
		authMethod = "none"
	}
	if authMethod != "none" && authMethod != "client_secret_post" && authMethod != "client_secret_basic" {
		return "", oauthErrf(400, "invalid_client_metadata", "invalid token_endpoint_auth_method")
	}
	return name, nil
}

// IntersectScopes returns scopes present in both lists.
func IntersectScopes(a, b []string) []string {
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	out := []string{}
	for _, x := range b {
		if set[x] {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// RegisterOAuthClient dynamic client registration (RFC 7591).
func (s *Service) RegisterOAuthClient(ctx context.Context, name string, redirectURIs []string, authMethod string) (*OAuthClient, string, error) {
	if !s.oauthConfig(ctx).DCREnabled {
		return nil, "", oauthErrf(403, "invalid_request", "dynamic client registration is disabled")
	}
	return s.createOAuthClient(ctx, "", name, redirectURIs, authMethod, false, "", "")
}

// CreateOAuthClientManual registers a client from the admin UI.
func (s *Service) CreateOAuthClientManual(ctx context.Context, id, name string, redirectURIs []string, authMethod string, secret string, actorUserID string) (*OAuthClient, string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = events.NewID()
	}
	if len(id) > 120 {
		return nil, "", oauthErrf(400, "invalid_client_metadata", "client id too long")
	}
	return s.createOAuthClient(ctx, id, name, redirectURIs, authMethod, true, secret, actorUserID)
}

func (s *Service) createOAuthClient(ctx context.Context, id, name string, redirectURIs []string, authMethod string, manual bool, secret string, actorUserID string) (*OAuthClient, string, error) {
	name, err := validateDCRInput(name, redirectURIs, authMethod)
	if err != nil {
		return nil, "", err
	}
	if authMethod == "" {
		authMethod = "none"
	}
	var secretHash []byte
	rawSecret := ""
	if authMethod != "none" {
		if secret == "" {
			rawSecret = auth.NewToken("flt_ocs_")
		} else {
			rawSecret = secret
		}
		secretHash = auth.HashToken(rawSecret)
	}
	if id == "" {
		id = events.NewID()
	}
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return nil, "", err
	}
	c := &OAuthClient{}
	err = s.DB.QueryRow(ctx, `insert into flutics.oauth_clients(id, name, redirect_uris, token_endpoint_auth_method, secret_hash, manual, org_id)
		values ($1,$2,$3,$4,$5,$6,$7) returning id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at`,
		id, name, redirectURIs, authMethod, secretHash, manual, orgID).Scan(
		&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	meta := map[string]any{"manual": manual, "name": name, "ip": RequestMetaFrom(ctx).IP}
	s.Audit(ctx, "", actorUserID, "", "oauth.client.register", c.ID, meta)
	return c, rawSecret, nil
}

func (s *Service) ListOAuthClients(ctx context.Context) ([]OAuthClient, error) {
	rows, err := s.DB.Query(ctx, `select id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at
		from flutics.oauth_clients order by created_at desc`)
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

// LookupOAuthClient resolves a DCR client id or HTTPS CIMD document URL in the request org.
func (s *Service) LookupOAuthClient(ctx context.Context, clientID string) (*OAuthClient, string) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return nil, "empty client_id"
	}
	c, err := s.GetOAuthClient(ctx, clientID)
	if err == nil {
		return c, ""
	}
	if !IsOAuthCIMDClientID(clientID) {
		return nil, "not registered in this organization"
	}
	c, err = s.oauthClientFromCIMD(ctx, clientID)
	if err != nil {
		return nil, OAuthCIMDLogReason(err)
	}
	return c, ""
}

func (s *Service) GetOAuthClient(ctx context.Context, id string) (*OAuthClient, error) {
	if IsOAuthCIMDClientID(id) {
		return s.oauthClientFromCIMD(ctx, id)
	}
	c := &OAuthClient{}
	err := s.DB.QueryRow(ctx, `select id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at
		from flutics.oauth_clients where id = $1`, id).Scan(
		&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt)
	if err != nil {
		return nil, ErrNotFound
	}
	return c, nil
}

func (s *Service) SetOAuthClientDisabled(ctx context.Context, id string, disabled bool, by string) error {
	tag, err := s.DB.Exec(ctx, `update flutics.oauth_clients set disabled = $2 where id = $1`, id, disabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err == nil {
		InvalidateOAuthCIMDCache(ctx, id)
	}
	if err == nil && disabled {
		if revErr := s.revokeOAuthClientTokens(ctx, id); revErr != nil {
			slog.ErrorContext(ctx, "oauth revoke client tokens on disable", "client_id", id, "err", revErr)
			return revErr
		}
		s.Audit(ctx, "", by, "", "oauth.client.disable", id, nil)
	}
	return err
}

func (s *Service) DeleteOAuthClient(ctx context.Context, id string, by string) error {
	if err := s.revokeOAuthClientTokens(ctx, id); err != nil {
		slog.ErrorContext(ctx, "oauth revoke client tokens on delete", "client_id", id, "err", err)
		return err
	}
	tag, err := s.DB.Exec(ctx, `delete from flutics.oauth_clients where id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err == nil {
		s.Audit(ctx, "", by, "", "oauth.client.delete", id, nil)
	}
	return err
}

func (s *Service) revokeOAuthClientTokens(ctx context.Context, clientID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where client_id = $1 and revoked_at is null`, clientID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where client_id = $1 and revoked_at is null`, clientID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RevokeOAuthForUser revokes grants and tokens when a user is suspended.
func (s *Service) RevokeOAuthForUser(ctx context.Context, userID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `update flutics.oauth_grants set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) OAuthClientSecretOK(ctx context.Context, id, secret string) bool {
	var hash []byte
	err := s.DB.QueryRow(ctx, `select secret_hash from flutics.oauth_clients where id = $1 and not disabled`, id).Scan(&hash)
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
		from flutics.oauth_grants g join flutics.oauth_clients c on c.id = g.client_id
		left join flutics.workspaces w on w.id = g.workspace_id
		where g.user_id = $1 and g.client_id = $2 and g.revoked_at is null`, userID, clientID).Scan(
		&g.ID, &g.WorkspaceID, &g.Workspace, &g.Scopes, &g.CreatedAt, &g.ClientName)
	if err != nil {
		return nil, ErrNotFound
	}
	return g, nil
}

func (s *Service) ListOAuthGrants(ctx context.Context, userID string) ([]OAuthGrant, error) {
	rows, err := s.DB.Query(ctx, `select g.id, g.client_id, c.name, g.workspace_id, w.slug, g.scopes, g.created_at
		from flutics.oauth_grants g join flutics.oauth_clients c on c.id = g.client_id
		left join flutics.workspaces w on w.id = g.workspace_id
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
	_ = workspaceID // legacy consent param; grants are not workspace-scoped
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return "", err
	}
	var id string
	err = s.DB.QueryRow(ctx, `insert into flutics.oauth_grants(user_id, client_id, workspace_id, scopes, org_id)
		values ($1,$2,null,$3,$4)
		on conflict (user_id, client_id) do update set workspace_id = null, scopes = excluded.scopes, revoked_at = null
		returning id`, userID, clientID, scopes, orgID).Scan(&id)
	if err != nil {
		return "", err
	}
	s.DB.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where grant_id = $1::uuid and revoked_at is null`, id)
	s.DB.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where grant_id = $1::uuid and revoked_at is null`, id)
	s.Audit(ctx, "", userID, "", "oauth.consent", clientID, map[string]any{"scopes": scopes})
	return id, nil
}

func (s *Service) RevokeOAuthGrant(ctx context.Context, userID, grantID string) error {
	var clientID string
	err := s.DB.QueryRow(ctx, `select client_id from flutics.oauth_grants where id = $1 and user_id = $2 and revoked_at is null`, grantID, userID).Scan(&clientID)
	if err != nil {
		return ErrNotFound
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `update flutics.oauth_grants set revoked_at = now() where id = $1`, grantID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where grant_id = $1 and revoked_at is null`, grantID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where grant_id = $1 and revoked_at is null`, grantID)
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
		return "", oauthErrf(400, "invalid_grant", "invalid redirect_uri")
	}
	raw := auth.NewToken("flt_oac_")
	familyID := events.NewID()
	exp := time.Now().Add(oauthCodeTTL)
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return "", err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.oauth_authorization_codes(code_hash, client_id, grant_id, user_id, redirect_uri, scopes, resource, workspace_id, code_challenge, expires_at, family_id, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,null,$8,$9,$10,$11)`,
		auth.HashToken(raw), in.ClientID, grantID, in.UserID, in.RedirectURI, scopes, in.Resource, in.CodeChallenge, exp, familyID, orgID)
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
	FamilyID    string
}

// RedeemOAuthAuthCode validates PKCE and marks the code used.
func (s *Service) RedeemOAuthAuthCode(ctx context.Context, code, clientID, redirectURI, verifier string) (*OAuthCodeRedemption, error) {
	h := auth.HashToken(code)
	var red OAuthCodeRedemption
	var challenge string
	var used *time.Time
	var exp time.Time
	var ws *string
	var familyID *string
	err := s.DB.QueryRow(ctx, `select grant_id, user_id, client_id, redirect_uri, scopes, resource, code_challenge, used_at, expires_at, workspace_id, family_id::text
		from flutics.oauth_authorization_codes where code_hash = $1`, h).Scan(
		&red.GrantID, &red.UserID, &red.ClientID, &red.RedirectURI, &red.Scopes, &red.Resource, &challenge, &used, &exp, &ws, &familyID)
	if err != nil {
		return nil, oauthErrf(400, "invalid_grant", "invalid authorization code")
	}
	if used != nil {
		if familyID != nil && *familyID != "" {
			s.revokeOAuthTokenFamily(ctx, *familyID)
			s.Audit(ctx, "", red.UserID, "", "oauth.code.reuse", red.ClientID, map[string]any{"family_id": *familyID})
		}
		return nil, oauthErrf(400, "invalid_grant", "authorization code already used")
	}
	if time.Now().After(exp) {
		return nil, oauthErrf(400, "invalid_grant", "authorization code expired")
	}
	if red.ClientID != clientID || red.RedirectURI != redirectURI {
		return nil, oauthErrf(400, "invalid_grant", "authorization code mismatch")
	}
	if !verifyPKCE(verifier, challenge) {
		return nil, oauthErrf(400, "invalid_grant", "invalid code_verifier")
	}
	tag, err := s.DB.Exec(ctx, `update flutics.oauth_authorization_codes set used_at = now() where code_hash = $1 and used_at is null`, h)
	if err != nil || tag.RowsAffected() == 0 {
		if familyID != nil && *familyID != "" {
			s.revokeOAuthTokenFamily(ctx, *familyID)
			s.Audit(ctx, "", red.UserID, "", "oauth.code.reuse", red.ClientID, map[string]any{"family_id": *familyID})
		}
		return nil, oauthErrf(400, "invalid_grant", "authorization code already used")
	}
	red.WorkspaceID = ws
	if familyID != nil {
		red.FamilyID = *familyID
	}
	s.Audit(ctx, "", red.UserID, "", "oauth.code.redeem", clientID, map[string]any{"grant_id": red.GrantID})
	return &red, nil
}

// ValidatePKCEChallenge checks S256 challenge form (43 base64url chars).
func ValidatePKCEChallenge(challenge string) bool {
	if len(challenge) != 43 {
		return false
	}
	for i := 0; i < len(challenge); i++ {
		c := challenge[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// ValidatePKCEVerifier checks RFC 7636 verifier length and charset.
func ValidatePKCEVerifier(verifier string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for i := 0; i < len(verifier); i++ {
		c := verifier[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~' {
			continue
		}
		return false
	}
	return true
}

func verifyPKCE(verifier, challenge string) bool {
	if !ValidatePKCEVerifier(verifier) || !ValidatePKCEChallenge(challenge) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

type OAuthTokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	Scope        string
}

// IssueOAuthTokensFromCode mints access + refresh tokens after code exchange.
func (s *Service) IssueOAuthTokensFromCode(ctx context.Context, red *OAuthCodeRedemption) (*OAuthTokenPair, error) {
	fid := red.FamilyID
	if fid == "" {
		fid = events.NewID()
	}
	return s.mintOAuthTokens(ctx, red.GrantID, red.UserID, red.ClientID, red.Scopes, red.Resource, nil, fid)
}

// IssueOAuthTokensFromRefresh rotates refresh tokens.
func (s *Service) IssueOAuthTokensFromRefresh(ctx context.Context, rawRefresh, clientID string) (*OAuthTokenPair, error) {
	h := auth.HashToken(rawRefresh)
	var grantID, userID, familyID string
	var scopes []string
	var resource string
	var revoked *time.Time
	var exp time.Time
	var grantScopes []string
	var grantRevoked *time.Time
	err := s.DB.QueryRow(ctx, `select r.grant_id, r.user_id, r.family_id::text, r.scopes, r.resource, r.revoked_at, r.expires_at, g.scopes, g.revoked_at
		from flutics.oauth_refresh_tokens r
		join flutics.oauth_grants g on g.id = r.grant_id
		join flutics.oauth_clients c on c.id = r.client_id
		join flutics.users u on u.id = r.user_id
		where r.token_hash = $1 and r.client_id = $2 and u.status = 'active' and g.revoked_at is null and not c.disabled`, h, clientID).Scan(
		&grantID, &userID, &familyID, &scopes, &resource, &revoked, &exp, &grantScopes, &grantRevoked)
	if err != nil {
		return nil, oauthErrf(400, "invalid_grant", "invalid refresh token")
	}
	if revoked != nil {
		s.revokeOAuthTokenFamily(ctx, familyID)
		s.Audit(ctx, "", userID, "", "oauth.refresh.reuse", clientID, map[string]any{"family_id": familyID})
		return nil, oauthErrf(400, "invalid_grant", "refresh token reuse detected")
	}
	if grantRevoked != nil {
		return nil, oauthErrf(400, "invalid_grant", "invalid refresh token")
	}
	scopes = IntersectScopes(scopes, grantScopes)
	if len(scopes) == 0 {
		return nil, oauthErrf(400, "invalid_grant", "invalid refresh token")
	}
	if time.Now().After(exp) {
		return nil, oauthErrf(400, "invalid_grant", "refresh token expired")
	}
	tag, err := s.DB.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where token_hash = $1 and revoked_at is null`, h)
	if err != nil || tag.RowsAffected() == 0 {
		s.revokeOAuthTokenFamily(ctx, familyID)
		s.Audit(ctx, "", userID, "", "oauth.refresh.reuse", clientID, map[string]any{"family_id": familyID})
		return nil, oauthErrf(400, "invalid_grant", "refresh token reuse detected")
	}
	return s.mintOAuthTokens(ctx, grantID, userID, clientID, scopes, resource, nil, familyID)
}

func (s *Service) revokeOAuthTokenFamily(ctx context.Context, familyID string) {
	s.DB.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where family_id = $1::uuid and revoked_at is null`, familyID)
	var grantIDs []string
	rows, _ := s.DB.Query(ctx, `select distinct grant_id::text from flutics.oauth_refresh_tokens where family_id = $1::uuid`, familyID)
	for rows != nil && rows.Next() {
		var g string
		rows.Scan(&g)
		grantIDs = append(grantIDs, g)
	}
	if rows != nil {
		rows.Close()
	}
	for _, g := range grantIDs {
		s.DB.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where grant_id = $1::uuid and revoked_at is null`, g)
	}
}

func (s *Service) mintOAuthTokens(ctx context.Context, grantID, userID, clientID string, scopes []string, resource string, _ *string, familyID string) (*OAuthTokenPair, error) {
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
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `insert into flutics.oauth_access_tokens(token_hash, prefix, grant_id, client_id, user_id, scopes, resource, workspace_id, expires_at, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,null,$8,$9)`,
		auth.HashToken(accessRaw), accessRaw[:12], grantID, clientID, userID, scopes, resource, accessExp, orgID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `insert into flutics.oauth_refresh_tokens(token_hash, family_id, grant_id, client_id, user_id, scopes, resource, workspace_id, expires_at, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,null,$8,$9)`,
		auth.HashToken(refreshRaw), familyID, grantID, clientID, userID, scopes, resource, refreshExp, orgID)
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
		from flutics.oauth_access_tokens t
		join flutics.users u on u.id = t.user_id
		join flutics.oauth_grants g on g.id = t.grant_id
		join flutics.oauth_clients c on c.id = t.client_id
		where t.token_hash = $1 and u.status = 'active' and g.revoked_at is null and not c.disabled`, auth.HashToken(raw)).Scan(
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
		tag, _ := s.DB.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where token_hash = $1 and client_id = $2 and revoked_at is null`, h, clientID)
		if tag.RowsAffected() > 0 {
			s.Audit(ctx, "", "", "", "oauth.token.revoke", clientID, map[string]any{"kind": "access"})
		}
		return nil
	}
	if strings.HasPrefix(raw, oauthRefreshPrefix) {
		var family string
		err := s.DB.QueryRow(ctx, `select family_id::text from flutics.oauth_refresh_tokens where token_hash = $1 and client_id = $2`, h, clientID).Scan(&family)
		if err == nil {
			s.revokeOAuthTokenFamily(ctx, family)
			s.Audit(ctx, "", "", "", "oauth.token.revoke", clientID, map[string]any{"kind": "refresh"})
		}
		return nil
	}
	return nil
}

// OAuthDCRClientsCleanupJob deletes stale dynamically registered clients with no grants.
func (s *Service) OAuthDCRClientsCleanupJob(ctx context.Context) error {
	cutoff := time.Now().Add(-oauthDCRClientMaxAge)
	tag, err := s.DB.Exec(ctx, `delete from flutics.oauth_clients c
		where not c.manual and c.created_at < $1
		and not exists (select 1 from flutics.oauth_grants g where g.client_id = c.id)`, cutoff)
	if err == nil && tag.RowsAffected() > 0 {
		s.Audit(ctx, "", "", "", "oauth.client.cleanup", "", map[string]any{"removed": tag.RowsAffected()})
	}
	return err
}
