package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func (s *Server) mountOAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.oauthAuthorizationServer)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("POST /oauth/register", s.oauthRegister)
	mux.HandleFunc("GET /oauth/authorize", s.oauthAuthorizeGET)
	mux.HandleFunc("POST /oauth/token", s.oauthToken)
	mux.HandleFunc("POST /oauth/revoke", s.oauthRevoke)
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if base, ok := orgPublicBaseURL(s, r); ok {
		return base
	}
	if s.Svc.Cfg.Cell.Mode {
		if ro, ok := core.RequestOrgFrom(r.Context()); ok {
			// Tenant routes must never advertise FLUTICS_PUBLIC_URL (often an internal listen URL).
			if origin, ok := cellRequestOrigin(r, s.Svc.Cfg); ok {
				return strings.TrimRight(origin, "/")
			}
			base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s.Svc.Cfg.Cell.BaseDomain), "."))
			return "https://" + strings.ToLower(string(ro.Slug)) + "." + base
		}
	}
	return strings.TrimRight(s.Svc.Cfg.PublicURL, "/")
}

func (s *Server) mcpResourceURL(r *http.Request) string {
	return s.publicBaseURL(r) + "/mcp"
}

func (s *Server) oauthResourceMetadataURL(r *http.Request) string {
	return s.publicBaseURL(r) + "/.well-known/oauth-protected-resource/mcp"
}

func (s *Server) setMCPWWWAuthenticate(w http.ResponseWriter, r *http.Request, errCode, desc string) {
	meta := s.oauthResourceMetadataURL(r)
	var parts []string
	parts = append(parts, `Bearer realm="flutics"`)
	parts = append(parts, `resource_metadata="`+meta+`"`)
	if errCode != "" {
		parts = append(parts, `error="`+errCode+`"`)
	}
	if desc != "" {
		parts = append(parts, `error_description="`+strings.ReplaceAll(desc, `"`, "'")+`"`)
	}
	w.Header().Set("WWW-Authenticate", strings.Join(parts, ", "))
}

func (s *Server) oauthProtectedResource(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	base := s.publicBaseURL(r)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"resource":                 s.mcpResourceURL(r),
		"authorization_servers":    []string{base},
		"scopes_supported":         core.MCPOAuthScopes,
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) oauthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	base := s.publicBaseURL(r)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + "/oauth/authorize",
		"token_endpoint":                                 base + "/oauth/token",
		"registration_endpoint":                          base + "/oauth/register",
		"revocation_endpoint":                            base + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                               core.MCPOAuthScopes,
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	if !s.Svc.Limiter.AllowStrict(r.Context(), "oauth-register:"+s.clientIP(r), 120, time.Minute) {
		writeOAuthTokenError(w, 429, "invalid_request", "too many registration attempts", false)
		return
	}
	var in struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&in); err != nil {
		writeOAuthTokenError(w, 400, "invalid_request", "invalid JSON", false)
		return
	}
	c, secret, err := s.Svc.RegisterOAuthClient(r.Context(), in.ClientName, in.RedirectURIs, in.TokenEndpointAuthMethod)
	if err != nil {
		oauthLogRegister(r.Context(), "", firstRedirectHost(in.RedirectURIs), "error", err.Error())
		writeOAuthErr(w, err)
		return
	}
	oauthLogRegister(r.Context(), c.ID, firstRedirectHost(in.RedirectURIs), "created", "")
	out := map[string]any{
		"client_id":                  c.ID,
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"token_endpoint_auth_method": c.TokenEndpointAuthMethod,
		"client_id_issued_at":        c.CreatedAt.Unix(),
	}
	if secret != "" {
		out["client_secret"] = secret
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	json.NewEncoder(w).Encode(out)
}

type oauthAuthParams struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
}

func (s *Server) parseOAuthAuthParams(r *http.Request) (oauthAuthParams, error) {
	q := r.URL.Query()
	p := oauthAuthParams{
		ResponseType:        q.Get("response_type"),
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		Scope:               q.Get("scope"),
		State:               q.Get("state"),
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		Resource:            q.Get("resource"),
	}
	if p.ResponseType != "code" {
		return p, &core.Error{Status: 400, Msg: "unsupported response_type"}
	}
	if p.ClientID == "" || p.RedirectURI == "" || p.CodeChallenge == "" {
		return p, &core.Error{Status: 400, Msg: "missing required parameter"}
	}
	if p.CodeChallengeMethod != "S256" {
		return p, &core.Error{Status: 400, Msg: "code_challenge_method must be S256"}
	}
	if !core.ValidatePKCEChallenge(p.CodeChallenge) {
		return p, &core.Error{Status: 400, Msg: "invalid code_challenge"}
	}
	if p.Resource == "" {
		p.Resource = s.mcpResourceURL(r)
	}
	if p.Resource != s.mcpResourceURL(r) {
		return p, &core.Error{Status: 400, Msg: "invalid resource"}
	}
	c, reason := s.Svc.LookupOAuthClient(r.Context(), p.ClientID)
	if c == nil || c.Disabled {
		if c != nil && c.Disabled {
			reason = "client_disabled"
		}
		if reason == "" {
			reason = "not_found"
		}
		oauthLogAuthorize(r.Context(), p.ClientID, p.RedirectURI, "unknown_client", reason)
		return p, &core.Error{Status: 400, Msg: oauthUnknownClientMessage(p.ClientID, reason)}
	}
	if !s.Svc.OAuthRedirectOK(r.Context(), p.ClientID, p.RedirectURI) {
		oauthLogAuthorize(r.Context(), p.ClientID, p.RedirectURI, "invalid_redirect_uri", "redirect_uri_not_listed")
		return p, &core.Error{Status: 400, Msg: "invalid redirect_uri"}
	}
	oauthLogAuthorize(r.Context(), p.ClientID, p.RedirectURI, "ok", "")
	return p, nil
}

func oauthScopesFromParam(scope string) []string {
	if scope == "" {
		return nil
	}
	return strings.Fields(scope)
}

func (s *Server) resolveOAuthScopes(scopeParam string) ([]string, error) {
	return core.NormalizeOAuthScopes(oauthScopesFromParam(scopeParam))
}

func (s *Server) oauthAuthorizeGET(w http.ResponseWriter, r *http.Request) {
	p, err := s.parseOAuthAuthParams(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	want, err := s.resolveOAuthScopes(p.Scope)
	if err != nil {
		desc := oauthErrorDescription(err)
		oauthLogAuthorize(r.Context(), p.ClientID, p.RedirectURI, "invalid_scope", desc)
		http.Redirect(w, r, redirectWithError(p.RedirectURI, "invalid_scope", p.State, s.publicBaseURL(r), desc), http.StatusFound)
		return
	}
	principal, authErr := s.authenticate(r, Session)
	if authErr != nil {
		next := r.URL.RequestURI()
		if s.Svc.Cfg.Cell.Mode {
			if ro, ok := core.RequestOrgFrom(r.Context()); ok {
				if p, ok := cell.SafeReturnPath(next); ok {
					loc := centralLoginURL(s.Svc.Cfg.Cell.CPIssuer, string(ro.Slug), p)
					http.Redirect(w, r, loc, http.StatusFound)
					return
				}
			}
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}
	grant, grantErr := s.Svc.GetOAuthGrant(r.Context(), principal.UserID, p.ClientID)
	if grantErr == nil {
		if scopesSubset(grant.Scopes, want) {
			code, err := s.issueAuthCode(r.Context(), grant.ID, principal.UserID, p, want, "")
			if err != nil {
				writeErr(w, err)
				return
			}
			http.Redirect(w, r, redirectWithCode(p.RedirectURI, code, p.State, s.publicBaseURL(r)), http.StatusFound)
			return
		}
	}
	// Needs consent UI
	q := r.URL.Query()
	q.Set("oauth", "1")
	http.Redirect(w, r, "/oauth/consent?"+q.Encode(), http.StatusFound)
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

func (s *Server) oauthConsent(c *Ctx) error {
	p, err := s.parseOAuthAuthParams(c.R)
	if err != nil {
		return err
	}
	var in struct {
		Action      string `json:"action"`
		WorkspaceID string `json:"workspace_id"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	loc, err := s.completeOAuthConsent(c.R, p, in.Action, in.WorkspaceID)
	if err != nil {
		return err
	}
	return c.OK(map[string]string{"redirect": loc})
}

func (s *Server) completeOAuthConsent(r *http.Request, p oauthAuthParams, action, workspaceID string) (string, error) {
	principal, authErr := s.authenticate(r, Session)
	if authErr != nil {
		return "", authErr
	}
	if action != "allow" && action != "deny" {
		return "", &core.Error{Status: 400, Msg: "action must be allow or deny"}
	}
	if action == "deny" {
		return redirectWithError(p.RedirectURI, "access_denied", p.State, s.publicBaseURL(r), ""), nil
	}
	norm, err := s.resolveOAuthScopes(p.Scope)
	if err != nil {
		return "", err
	}
	wss, _ := s.Svc.ListUserWorkspaces(r.Context(), principal.UserID)
	if len(wss) == 0 {
		return "", &core.Error{Status: 400, Msg: "no workspace membership"}
	}
	_ = workspaceID // legacy; OAuth tokens are not workspace-bound
	grantID, err := s.Svc.UpsertOAuthGrant(r.Context(), principal.UserID, p.ClientID, "", norm)
	if err != nil {
		return "", err
	}
	code, err := s.issueAuthCode(r.Context(), grantID, principal.UserID, p, norm, "")
	if err != nil {
		return "", err
	}
	return redirectWithCode(p.RedirectURI, code, p.State, s.publicBaseURL(r)), nil
}

func (s *Server) issueAuthCode(ctx context.Context, grantID, userID string, p oauthAuthParams, scopes []string, workspaceID string) (string, error) {
	return s.Svc.IssueOAuthAuthCode(ctx, grantID, core.OAuthAuthCodeInput{
		ClientID: p.ClientID, RedirectURI: p.RedirectURI, Scopes: scopes, Resource: p.Resource,
		CodeChallenge: p.CodeChallenge, UserID: userID, WorkspaceID: workspaceID,
	})
}

func redirectWithCode(redirectURI, code, state, issuer string) string {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	if issuer != "" {
		q.Set("iss", issuer)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func redirectWithError(redirectURI, errCode, state, issuer, description string) string {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	q.Set("error", errCode)
	if description != "" {
		q.Set("error_description", description)
	}
	if state != "" {
		q.Set("state", state)
	}
	if issuer != "" {
		q.Set("iss", issuer)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func oauthErrorDescription(err error) string {
	var ce *core.Error
	if errors.As(err, &ce) && ce.Msg != "" {
		return ce.Msg
	}
	return err.Error()
}

func firstRedirectHost(uris []string) string {
	if len(uris) == 0 {
		return ""
	}
	return oauthURLHost(uris[0])
}

func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	ip := s.clientIP(r)
	if !s.Svc.Limiter.AllowStrict(r.Context(), "oauth-token:"+ip, 600, time.Minute) {
		writeOAuthTokenError(w, 429, "invalid_request", "rate limit exceeded", false)
		return
	}
	clientID, clientSecret, body := s.parseOAuthTokenAuth(r)
	if clientID != "" && !s.Svc.Limiter.AllowStrict(r.Context(), "oauth-token-client:"+clientID, 120, time.Minute) {
		writeOAuthTokenError(w, 429, "invalid_request", "rate limit exceeded", false)
		return
	}
	grantType := body.Get("grant_type")
	switch grantType {
	case "authorization_code":
		s.oauthTokenAuthCode(w, r, clientID, clientSecret, body)
	case "refresh_token":
		s.oauthTokenRefresh(w, r, clientID, clientSecret, body)
	default:
		writeOAuthTokenError(w, 400, "unsupported_grant_type", "unsupported grant_type", false)
	}
}

func (s *Server) parseOAuthTokenAuth(r *http.Request) (clientID, secret string, vals url.Values) {
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	vals, _ = url.ParseQuery(string(b))
	clientID = vals.Get("client_id")
	secret = vals.Get("client_secret")
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(ah, "Basic ") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ah, "Basic "))
		if err == nil {
			parts := strings.SplitN(string(raw), ":", 2)
			if len(parts) == 2 {
				if clientID == "" {
					clientID = parts[0]
				}
				if secret == "" {
					secret = parts[1]
				}
			}
		}
	}
	return clientID, secret, vals
}

func (s *Server) oauthClientAuthOK(ctx context.Context, clientID, secret string) bool {
	c, err := s.Svc.GetOAuthClient(ctx, clientID)
	if err != nil || c.Disabled {
		return false
	}
	if c.TokenEndpointAuthMethod == "none" {
		return true
	}
	return secret != "" && s.Svc.OAuthClientSecretOK(ctx, clientID, secret)
}

func (s *Server) oauthTokenAuthCode(w http.ResponseWriter, r *http.Request, clientID, secret string, body url.Values) {
	if !s.oauthClientAuthOK(r.Context(), clientID, secret) {
		oauthLogToken(r.Context(), clientID, body.Get("redirect_uri"), "invalid_client", "client_auth_failed")
		writeOAuthTokenError(w, 401, "invalid_client", "invalid client", true)
		return
	}
	red, err := s.Svc.RedeemOAuthAuthCode(r.Context(), body.Get("code"), clientID, body.Get("redirect_uri"), body.Get("code_verifier"))
	if err != nil {
		st, code, desc, basic := oauthErrFromCore(err)
		oauthLogToken(r.Context(), clientID, body.Get("redirect_uri"), "error", code)
		writeOAuthTokenError(w, st, code, desc, basic)
		return
	}
	if body.Get("resource") != "" && body.Get("resource") != red.Resource {
		oauthLogToken(r.Context(), clientID, body.Get("redirect_uri"), "error", "resource_mismatch")
		writeOAuthTokenError(w, 400, "invalid_grant", "resource mismatch", false)
		return
	}
	pair, err := s.Svc.IssueOAuthTokensFromCode(r.Context(), red)
	if err != nil {
		st, code, desc, basic := oauthErrFromCore(err)
		oauthLogToken(r.Context(), clientID, body.Get("redirect_uri"), "error", code)
		writeOAuthTokenError(w, st, code, desc, basic)
		return
	}
	oauthLogToken(r.Context(), clientID, body.Get("redirect_uri"), "issued", "")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"access_token":  pair.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    pair.ExpiresIn,
		"refresh_token": pair.RefreshToken,
		"scope":         pair.Scope,
	})
}

func (s *Server) oauthTokenRefresh(w http.ResponseWriter, r *http.Request, clientID, secret string, body url.Values) {
	if !s.oauthClientAuthOK(r.Context(), clientID, secret) {
		writeOAuthTokenError(w, 401, "invalid_client", "invalid client", true)
		return
	}
	pair, err := s.Svc.IssueOAuthTokensFromRefresh(r.Context(), body.Get("refresh_token"), clientID)
	if err != nil {
		st, code, desc, basic := oauthErrFromCore(err)
		writeOAuthTokenError(w, st, code, desc, basic)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"access_token":  pair.AccessToken,
		"expires_in":    pair.ExpiresIn,
		"refresh_token": pair.RefreshToken,
		"scope":         pair.Scope,
		"token_type":    "Bearer",
	})
}

func (s *Server) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	clientID, secret, body := s.parseOAuthTokenAuth(r)
	if !s.oauthClientAuthOK(r.Context(), clientID, secret) {
		writeOAuthTokenError(w, 401, "invalid_client", "invalid client", true)
		return
	}
	_ = s.Svc.RevokeOAuthToken(r.Context(), body.Get("token"), clientID)
	w.WriteHeader(200)
}

// ---- API routes (session) ----

func (s *Server) oauthConsentInfo(c *Ctx) error {
	p, err := s.parseOAuthAuthParams(c.R)
	if err != nil {
		return err
	}
	client, err := s.Svc.GetOAuthClient(c.R.Context(), p.ClientID)
	if err != nil {
		return err
	}
	norm, err := s.resolveOAuthScopes(p.Scope)
	if err != nil {
		return err
	}
	host := ""
	if u, err := url.Parse(p.RedirectURI); err == nil {
		host = u.Host
	}
	return c.OK(map[string]any{
		"client":        map[string]any{"id": client.ID, "name": client.Name},
		"redirect_host": host,
		"scopes":        scopeLabels(norm),
		"params":        p,
	})
}

func scopeLabels(scopes []string) []map[string]string {
	labels := map[string]string{
		rbac.AppsRead:    "Read apps and run read-only queries",
		rbac.AppsCreate:  "Create and publish apps",
		rbac.AppsUpdate:  "Update app manifests and settings",
		rbac.AppsExecute: "Run app actions and write queries",
	}
	out := []map[string]string{}
	for _, sc := range scopes {
		out = append(out, map[string]string{"scope": sc, "label": labels[sc]})
	}
	return out
}

func (s *Server) listOAuthGrants(c *Ctx) error {
	grants, err := s.Svc.ListOAuthGrants(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(grants)
}

func (s *Server) revokeOAuthGrant(c *Ctx) error {
	if err := s.Svc.RevokeOAuthGrant(c.R.Context(), c.P.UserID, c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]bool{"ok": true})
}

func (s *Server) listAdminOAuthClients(c *Ctx) error {
	clients, err := s.Svc.ListOAuthClients(c.R.Context())
	if err != nil {
		return err
	}
	cfg := s.Svc.OAuthConfig(c.R.Context())
	return c.OK(map[string]any{"clients": clients, "dcr_enabled": cfg.DCREnabled})
}

func (s *Server) createAdminOAuthClient(c *Ctx) error {
	var in struct {
		ID                      string   `json:"id"`
		Name                    string   `json:"name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		ClientSecret            string   `json:"client_secret"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	client, secret, err := s.Svc.CreateOAuthClientManual(c.R.Context(), in.ID, in.Name, in.RedirectURIs, in.TokenEndpointAuthMethod, in.ClientSecret, c.P.UserID)
	if err != nil {
		return err
	}
	out := map[string]any{"client": client}
	if secret != "" {
		out["client_secret"] = secret
	}
	return c.OK(out)
}

func (s *Server) patchAdminOAuthClient(c *Ctx) error {
	var in struct {
		Disabled *bool `json:"disabled"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Disabled != nil {
		if err := s.Svc.SetOAuthClientDisabled(c.R.Context(), c.Param("id"), *in.Disabled, c.P.UserID); err != nil {
			return err
		}
	}
	return c.OK(map[string]bool{"ok": true})
}

func (s *Server) putAdminOAuthSettings(c *Ctx) error {
	var in core.OAuthConfig
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.PutOAuthConfig(c.R.Context(), c.P.UserID, in); err != nil {
		return err
	}
	return c.OK(map[string]bool{"ok": true})
}

func (s *Server) deleteAdminOAuthClient(c *Ctx) error {
	if err := s.Svc.DeleteOAuthClient(c.R.Context(), c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]bool{"ok": true})
}

func oauthUnknownClientMessage(clientID, reason string) string {
	_ = reason // server log only; do not echo lookup/CIMD details to clients
	if core.IsOAuthCIMDClientID(clientID) {
		return "unknown client: use a reachable HTTPS client metadata document whose client_id matches the URL, or register via dynamic client registration"
	}
	return "unknown client: register the client with POST /oauth/register on this host, or use an HTTPS client metadata document URL as client_id"
}

func oauthClientIDForLog(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 120 {
		return id
	}
	if u, err := url.Parse(id); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host + u.Path
	}
	return id[:120] + "…"
}
