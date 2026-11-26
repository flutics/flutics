package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/manifest"
)

type snowflakeOAuthState struct {
	UserID       string `json:"u"`
	ConnectionID string `json:"c"`
	ReturnTo     string `json:"r"`
	Nonce        string `json:"n"`
	Exp          int64  `json:"exp"`
	// Admin marks an instance-admin "Connect & test" flow: no workspace
	// eligibility is required, but the callback re-checks instance admin.
	Admin bool `json:"a,omitempty"`
}

// encodeSnowflakeOAuthState makes the sealed (binary) state URL-safe ASCII.
// Snowflake answers a non-UTF-8 state with an empty, untyped 400, which
// browsers save as a file named "authorize".
func encodeSnowflakeOAuthState(sealed []byte) string {
	return base64.RawURLEncoding.EncodeToString(sealed)
}

func decodeSnowflakeOAuthState(raw string) []byte {
	if b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(raw, "=")); err == nil {
		return b
	}
	return []byte(raw) // states issued by 1.7.3 and earlier
}

func snowflakePKCEVerifier() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func snowflakeOAuthNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SnowflakeOAuthStartURL builds the Snowflake authorize URL for a user connection.
func (s *Service) SnowflakeOAuthStartURL(ctx context.Context, userID, connID, returnTo string) (string, error) {
	return s.snowflakeOAuthStart(ctx, userID, connID, returnTo, false)
}

// SnowflakeAdminOAuthStartURL starts user OAuth for an instance admin testing
// a connection: it needs no workspace or group membership. The route is
// InstanceAdmin-only and the callback re-checks admin status.
func (s *Service) SnowflakeAdminOAuthStartURL(ctx context.Context, userID, connID, returnTo string) (string, error) {
	if p := SafeRedirectPath(returnTo); p == "" {
		returnTo = s.snowflakeSettingsReturn(ctx, userID, connID, "instance/connections")
	}
	return s.snowflakeOAuthStart(ctx, userID, connID, returnTo, true)
}

// snowflakeSettingsReturn builds a workspace-qualified settings path (e.g.
// /w/acme/settings/account/my-connections) for post-OAuth redirects. A bare
// /settings/... path is not a shell route and would bounce through the SPA
// catch-all to Home. Returns "" when the user has no reachable workspace.
func (s *Service) snowflakeSettingsReturn(ctx context.Context, userID, connID, section string) string {
	var slug string
	_ = s.DB.QueryRow(ctx, `select w.slug from flutics.workspace_connections wc
		join flutics.workspaces w on w.id = wc.workspace_id
		where wc.connection_id = $2 and (
			exists(select 1 from flutics.workspace_members m where m.workspace_id = wc.workspace_id and m.user_id = $1)
			or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
				where gm.user_id = $1 and g.workspace_id = wc.workspace_id))
			and (wc.require_group = '' or exists(
				select 1 from flutics.groups rg
				join flutics.group_members rgm on rgm.group_id = rg.id
				where rg.workspace_id = wc.workspace_id and rg.slug = wc.require_group and rgm.user_id = $1))
		order by w.slug limit 1`, userID, connID).Scan(&slug)
	if slug == "" {
		_ = s.DB.QueryRow(ctx, `select w.slug from flutics.workspaces w
			where exists(select 1 from flutics.workspace_members m where m.workspace_id = w.id and m.user_id = $1)
			or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
				where g.workspace_id = w.id and gm.user_id = $1)
			order by w.slug limit 1`, userID).Scan(&slug)
	}
	if slug == "" {
		return ""
	}
	return "/w/" + url.PathEscape(slug) + "/settings/" + section
}

func (s *Service) snowflakeOAuthStart(ctx context.Context, userID, connID, returnTo string, admin bool) (string, error) {
	var account, clientID, secretName, authMethod string
	err := s.DB.QueryRow(ctx, `select account, oauth_client_id, oauth_client_secret_secret, auth_method from flutics.connections where id = $1`, connID).
		Scan(&account, &clientID, &secretName, &authMethod)
	if noRows(err) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if authMethod != "oauth_user" {
		return "", errf(400, "connection does not use user OAuth")
	}
	if _, err := s.loadConnectionOAuthSecret(ctx, connID, secretName); err != nil {
		return "", errf(500, "OAuth client secret is not configured")
	}
	if admin {
		if !s.IsInstanceAdmin(ctx, userID) {
			return "", errf(403, "instance admin required")
		}
	} else {
		var ok bool
		_ = s.DB.QueryRow(ctx, `select true from flutics.workspace_connections wc
		where wc.connection_id = $2 and (
			exists(select 1 from flutics.workspace_members m where m.workspace_id = wc.workspace_id and m.user_id = $1)
			or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
				where gm.user_id = $1 and g.workspace_id = wc.workspace_id))
		and (wc.require_group = '' or exists(
			select 1 from flutics.groups rg
			join flutics.group_members rgm on rgm.group_id = rg.id
			where rg.workspace_id = wc.workspace_id and rg.slug = wc.require_group and rgm.user_id = $1))
		limit 1`, userID, connID).Scan(&ok)
		if !ok {
			return "", errf(403, "connection is not enabled in your workspaces")
		}
	}
	st := snowflakeOAuthState{UserID: userID, ConnectionID: connID, ReturnTo: SafeRedirectPath(returnTo), Exp: time.Now().Add(10 * time.Minute).Unix(), Admin: admin}
	verifier, challenge, err := snowflakePKCEVerifier()
	if err != nil {
		return "", err
	}
	nonce, err := snowflakeOAuthNonce()
	if err != nil {
		return "", err
	}
	st.Nonce = nonce
	_, _ = s.DB.Exec(ctx, `delete from flutics.snowflake_oauth_pending where exp < now()`)
	if _, err := s.DB.Exec(ctx, `insert into flutics.snowflake_oauth_pending(nonce, user_id, connection_id, code_verifier, return_to, exp, org_id)
		values ($1,$2,$3,$4,$5, now() + interval '10 minutes', (select u.org_id from flutics.users u where u.id = $2))`, nonce, userID, connID, verifier, st.ReturnTo); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(st)
	sealed, err := s.Ring().Seal(raw)
	if err != nil {
		return "", err
	}
	redirect := snowflakeOAuthRedirectURI(s.Cfg)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirect)
	q.Set("scope", "refresh_token session:role-any")
	q.Set("state", encodeSnowflakeOAuthState(sealed))
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return s.snowflakeBaseURL(account) + "/oauth/authorize?" + q.Encode(), nil
}

func snowflakeOAuthRedirectURI(cfg config.Config) string {
	base := strings.TrimRight(cfg.PublicURL, "/")
	return base + "/api/v1/auth/snowflake/callback"
}

// CompleteSnowflakeOAuthCallback exchanges the code and stores the refresh token.
// sessionUserID must match the user who started the flow.
func (s *Service) CompleteSnowflakeOAuthCallback(ctx context.Context, sessionUserID, code, stateRaw string) (returnTo string, err error) {
	if sessionUserID == "" {
		return "", errf(401, "sign in required")
	}
	plain, err := s.Ring().Open(decodeSnowflakeOAuthState(stateRaw))
	if err != nil {
		return "", errf(400, "invalid OAuth state")
	}
	var st snowflakeOAuthState
	if json.Unmarshal(plain, &st) != nil || st.Exp < time.Now().Unix() || st.Nonce == "" {
		return "", errf(400, "OAuth state expired")
	}
	if st.UserID != sessionUserID {
		return "", errf(403, "OAuth state user mismatch")
	}
	if st.Admin && !s.IsInstanceAdmin(ctx, sessionUserID) {
		return "", errf(403, "instance admin required")
	}
	var verifier, returnPath string
	var connID string
	err = s.DB.QueryRow(ctx, `delete from flutics.snowflake_oauth_pending where nonce = $1 and user_id = $2 and connection_id = $3 and exp >= now()
		returning code_verifier, return_to, connection_id`, st.Nonce, sessionUserID, st.ConnectionID).Scan(&verifier, &returnPath, &connID)
	if noRows(err) {
		return "", errf(400, "OAuth state already used or expired")
	}
	if err != nil {
		return "", err
	}
	var account, clientID, secretName string
	if err := s.DB.QueryRow(ctx, `select account, oauth_client_id, oauth_client_secret_secret from flutics.connections where id = $1`, connID).
		Scan(&account, &clientID, &secretName); err != nil {
		return "", err
	}
	secret, err := s.loadConnectionOAuthSecret(ctx, connID, secretName)
	if err != nil {
		return "", err
	}
	var wsID string
	_ = s.DB.QueryRow(ctx, `select wc.workspace_id from flutics.workspace_connections wc
		where wc.connection_id = $2 and (
			exists(select 1 from flutics.workspace_members m where m.workspace_id = wc.workspace_id and m.user_id = $1)
			or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
				where gm.user_id = $1 and g.workspace_id = wc.workspace_id))
		limit 1`, sessionUserID, connID).Scan(&wsID)
	client := s.snowflakeOAuthClient(wsID)
	tr, err := client.ExchangeCode(ctx, account, clientID, secret, code, snowflakeOAuthRedirectURI(s.Cfg), verifier)
	if err != nil {
		e := mapSnowflakeExecErr(err)
		if ae, ok := AsError(e); ok {
			detail := strings.TrimSpace(ae.Msg)
			if detail == "" {
				detail = ae.Code
			}
			return "", codedErr(502, "snowflake_oauth_failed", "Snowflake did not accept the sign-in (%s). Check the connection's OAuth client ID and secret, and that the security integration's OAUTH_REDIRECT_URI is %s", detail, snowflakeOAuthRedirectURI(s.Cfg))
		}
		return "", e
	}
	if err := s.putUserRefreshToken(ctx, sessionUserID, connID, tr.RefreshToken, sessionUserID); err != nil {
		return "", err
	}
	s.Audit(ctx, wsID, sessionUserID, "", "snowflake.oauth.connect", connID, nil)
	if p := SafeRedirectPath(returnPath); p != "" {
		return p, nil
	}
	section := "account/my-connections"
	if st.Admin {
		section = "instance/connections"
	}
	if p := s.snowflakeSettingsReturn(ctx, sessionUserID, connID, section); p != "" {
		return p, nil
	}
	return "/", nil
}

// SnowflakeOAuthStatus lists every connection the user may use, with a
// per-user status: OAuth connections they have (or have not) linked, and
// keypair connections as not_required (they run under a service identity).
func (s *Service) SnowflakeOAuthStatus(ctx context.Context, userID string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `select distinct c.id, wc.alias, w.slug, c.account, c.auth_method, c.service_user,
		exists(select 1 from flutics.snowflake_user_oauth t where t.user_id = $1 and t.connection_id = c.id) as connected
		from flutics.connections c
		join flutics.workspace_connections wc on wc.connection_id = c.id
		join flutics.workspaces w on w.id = wc.workspace_id
		where (
			exists(select 1 from flutics.workspace_members m where m.workspace_id = wc.workspace_id and m.user_id = $1)
			or exists(select 1 from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
				where gm.user_id = $1 and g.workspace_id = wc.workspace_id))
			and (wc.require_group = '' or exists(
				select 1 from flutics.groups rg
				join flutics.group_members rgm on rgm.group_id = rg.id
				where rg.workspace_id = wc.workspace_id and rg.slug = wc.require_group and rgm.user_id = $1))
		order by wc.alias`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, alias, workspace, account, method, serviceUser string
		var connected bool
		if err := rows.Scan(&id, &alias, &workspace, &account, &method, &serviceUser, &connected); err != nil {
			return nil, err
		}
		status, identity := "not_required", serviceUser
		if method == "oauth_user" {
			identity = ""
			status = "not_connected"
			if connected {
				status, identity = "connected", "Your Snowflake sign-in"
			}
		}
		out = append(out, map[string]any{
			"connection_id": id, "alias": alias, "workspace": workspace, "account": account, "auth_method": method,
			"status": status, "identity": identity, "connected": status == "connected",
		})
	}
	return out, rows.Err()
}

func (s *Service) DisconnectSnowflakeOAuth(ctx context.Context, userID, connID string) error {
	if err := s.deleteUserRefreshToken(ctx, userID, connID); err != nil {
		return err
	}
	s.Audit(ctx, "", userID, "", "snowflake.oauth.disconnect", connID, nil)
	return nil
}

// AdminConnectionInfo is an instance-level Snowflake connection.
type AdminConnectionInfo struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Kind             string    `json:"kind"`
	Account          string    `json:"account"`
	AuthMethod       string    `json:"auth_method"`
	OAuthClientID    string    `json:"oauth_client_id,omitempty"`
	HasSecret        bool      `json:"has_secret"`
	ServiceUser      string    `json:"service_user,omitempty"`
	PrivateKeySecret string    `json:"private_key_secret,omitempty"`
	DefaultRole      string    `json:"default_role"`
	DefaultWarehouse string    `json:"default_warehouse"`
	Warehouses       []string  `json:"warehouses"`
	AllowedRoles     []string  `json:"allowed_roles"`
	Availability     string    `json:"availability"`
	Workspaces       []string  `json:"workspaces,omitempty"`
	WorkspaceIDs     []string  `json:"workspace_ids"`
	OAuthRedirectURL string    `json:"oauth_redirect_url"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type AdminConnectionInput struct {
	ConnectionInput
	AuthMethod       string   `json:"auth_method"`
	ServiceUser      string   `json:"service_user"`
	PrivateKeySecret string   `json:"private_key_secret"`
	AllowedRoles     []string `json:"allowed_roles"`
	Availability     string   `json:"availability"`
	WorkspaceIDs     []string `json:"workspace_ids"`
}

func (s *Service) ListAdminConnections(ctx context.Context) ([]*AdminConnectionInfo, error) {
	rows, err := s.DB.Query(ctx, `select c.id, c.name, c.kind, c.account, c.auth_method, c.oauth_client_id,
		(c.oauth_client_secret_secret <> '' or c.oauth_client_secret_enc is not null), c.service_user, c.private_key_secret,
		c.default_role, c.default_warehouse, c.warehouses, c.allowed_roles, c.availability, c.updated_at
		from flutics.connections c order by c.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AdminConnectionInfo{}
	for rows.Next() {
		c := &AdminConnectionInfo{Workspaces: []string{}, WorkspaceIDs: []string{}, OAuthRedirectURL: snowflakeOAuthRedirectURI(s.Cfg)}
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Account, &c.AuthMethod, &c.OAuthClientID, &c.HasSecret,
			&c.ServiceUser, &c.PrivateKeySecret, &c.DefaultRole, &c.DefaultWarehouse, &c.Warehouses, &c.AllowedRoles, &c.Availability, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range out {
		ws, _ := s.connectionWorkspaceSlugs(ctx, c.ID)
		c.Workspaces = ws
		if ids, err := s.connectionAvailabilityIDs(ctx, c.ID); err == nil {
			c.WorkspaceIDs = ids
		}
	}
	return out, nil
}

// connectionAvailabilityIDs lists the workspaces a "selected" connection is offered to.
func (s *Service) connectionAvailabilityIDs(ctx context.Context, connID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select workspace_id::text from flutics.connection_availability where connection_id = $1 order by workspace_id`, connID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) connectionWorkspaceSlugs(ctx context.Context, connID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select w.slug from flutics.workspace_connections wc join flutics.workspaces w on w.id = wc.workspace_id where wc.connection_id = $1 order by w.slug`, connID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var slugs []string
	for rows.Next() {
		var sl string
		rows.Scan(&sl)
		slugs = append(slugs, sl)
	}
	return slugs, rows.Err()
}

func (s *Service) CreateAdminConnection(ctx context.Context, userID string, in AdminConnectionInput) (*AdminConnectionInfo, error) {
	if err := in.ConnectionInput.normalize(true); err != nil {
		return nil, err
	}
	auth := strings.TrimSpace(in.AuthMethod)
	if auth == "" {
		auth = "oauth_user"
	}
	if auth == "keypair" {
		if err := s.validateKeypairConnection(ctx, in.ServiceUser, in.PrivateKeySecret, in.AllowedRoles); err != nil {
			return nil, err
		}
	} else if auth != "oauth_user" {
		return nil, errf(400, "auth_method must be oauth_user or keypair")
	}
	avail := strings.TrimSpace(in.Availability)
	if avail == "" {
		avail = "selected"
	}
	allowedRoles := in.AllowedRoles
	if allowedRoles == nil {
		allowedRoles = []string{}
	}
	var id string
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return nil, err
	}
	err = s.DB.QueryRow(ctx, `insert into flutics.connections(name, kind, account, oauth_client_id, default_role, default_warehouse, warehouses,
		auth_method, service_user, private_key_secret, allowed_roles, availability, created_by, updated_by, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13,$14) returning id`,
		in.Name, in.Kind, in.Account, in.OAuthClientID, in.DefaultRole, in.DefaultWarehouse, in.Warehouses,
		auth, in.ServiceUser, in.PrivateKeySecret, allowedRoles, avail, nullable(userID), oid).Scan(&id)
	if err != nil {
		if isUnique(err) {
			return nil, errf(409, "connection name already exists")
		}
		return nil, err
	}
	if in.OAuthClientSecret != "" {
		if _, err := s.storeConnectionOAuthSecret(ctx, id, userID, in.OAuthClientSecret); err != nil {
			return nil, err
		}
	}
	if err := s.setConnectionAvailability(ctx, id, avail, in.WorkspaceIDs); err != nil {
		return nil, err
	}
	s.Audit(ctx, "", userID, "", "connection.admin.create", in.Name, nil)
	return s.getAdminConnection(ctx, id)
}

func (s *Service) setConnectionAvailability(ctx context.Context, connID, avail string, wsIDs []string) error {
	if avail == "all" {
		_, err := s.DB.Exec(ctx, `delete from flutics.connection_availability where connection_id = $1`, connID)
		return err
	}
	_, err := s.DB.Exec(ctx, `delete from flutics.connection_availability where connection_id = $1`, connID)
	if err != nil {
		return err
	}
	for _, ws := range wsIDs {
		if ws == "" {
			continue
		}
		if _, err := s.DB.Exec(ctx, `insert into flutics.connection_availability(org_id, connection_id, workspace_id)
			values ((select w.org_id from flutics.workspaces w where w.id = $2),$1,$2) on conflict do nothing`, connID, ws); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) getAdminConnection(ctx context.Context, id string) (*AdminConnectionInfo, error) {
	list, err := s.ListAdminConnections(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.ID == id {
			return c, nil
		}
	}
	return nil, ErrNotFound
}

// EnableWorkspaceConnection opts a workspace into a global connection under alias.
func (s *Service) EnableWorkspaceConnection(ctx context.Context, wsID, userID, connID, alias, requireGroup string, allowedRoles []string) error {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return errf(400, "alias is required")
	}
	if !connNameRe.MatchString(alias) {
		return errf(400, "alias must be a lowercase identifier (letters, digits, underscores)")
	}
	requireGroup = strings.TrimSpace(requireGroup)
	if requireGroup != "" && !wsSlugRe.MatchString(requireGroup) {
		return errf(400, "require_group must be a workspace group slug")
	}
	var avail string
	var globalAllowedRoles []string
	if err := s.DB.QueryRow(ctx, `select availability, allowed_roles from flutics.connections where id = $1`, connID).Scan(&avail, &globalAllowedRoles); noRows(err) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if requireGroup != "" {
		var exists bool
		if err := s.DB.QueryRow(ctx, `select exists(
			select 1 from flutics.groups where workspace_id = $1 and slug = $2
		)`, wsID, requireGroup).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errf(400, "require_group must name a group in this workspace")
		}
	}
	if avail == "selected" {
		var ok bool
		_ = s.DB.QueryRow(ctx, `select true from flutics.connection_availability where connection_id = $1 and workspace_id = $2`, connID, wsID).Scan(&ok)
		if !ok {
			return errf(403, "connection is not available to this workspace")
		}
	}
	if allowedRoles == nil {
		allowedRoles = []string{}
	}
	for i, role := range allowedRoles {
		role = strings.TrimSpace(role)
		if !manifest.ValidSnowflakeIdent(role) {
			return errf(400, "allowed_roles entries must be unquoted Snowflake identifiers")
		}
		if len(globalAllowedRoles) > 0 && !containsFold(globalAllowedRoles, role) {
			return errf(400, "allowed_roles must be a subset of the connection's role allowlist")
		}
		allowedRoles[i] = role
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.workspace_connections(workspace_id, connection_id, alias, require_group, allowed_roles, enabled_by, org_id)
		values ($1,$2,$3,$4,$5,$6,(select w.org_id from flutics.workspaces w where w.id = $1))
		on conflict (workspace_id, connection_id) do update set alias = excluded.alias, require_group = excluded.require_group, allowed_roles = excluded.allowed_roles`,
		wsID, connID, alias, requireGroup, allowedRoles, nullable(userID))
	return err
}

func (s *Service) ListAvailableConnections(ctx context.Context, wsID string) ([]*AdminConnectionInfo, error) {
	rows, err := s.DB.Query(ctx, `select c.id, c.name, c.kind, c.account, c.auth_method, c.oauth_client_id,
		(c.oauth_client_secret_secret <> '' or c.oauth_client_secret_enc is not null), c.service_user, c.private_key_secret,
		c.default_role, c.default_warehouse, c.warehouses, c.allowed_roles, c.availability, c.updated_at
		from flutics.connections c
		where (c.availability = 'all' or exists(select 1 from flutics.connection_availability a where a.connection_id = c.id and a.workspace_id = $1))
		and not exists(select 1 from flutics.workspace_connections wc where wc.connection_id = c.id and wc.workspace_id = $1)
		order by c.name`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AdminConnectionInfo{}
	for rows.Next() {
		c := &AdminConnectionInfo{}
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Account, &c.AuthMethod, &c.OAuthClientID, &c.HasSecret,
			&c.ServiceUser, &c.PrivateKeySecret, &c.DefaultRole, &c.DefaultWarehouse, &c.Warehouses, &c.AllowedRoles, &c.Availability, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
