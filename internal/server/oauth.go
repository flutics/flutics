package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

func (s *Server) mountOAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.oauthProtectedResource)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.oauthAuthorizationServer)
	mux.HandleFunc("GET /.well-known/openid-configuration", s.oauthAuthorizationServer)
	mux.HandleFunc("POST /oauth/register", s.oauthRegister)
	mux.HandleFunc("GET /oauth/authorize", s.oauthAuthorizeGET)
	mux.HandleFunc("POST /oauth/authorize", s.oauthAuthorizePOSTForm)
	mux.HandleFunc("POST /oauth/token", s.oauthToken)
	mux.HandleFunc("POST /oauth/revoke", s.oauthRevoke)
}

func (s *Server) publicBaseURL() string {
	return strings.TrimRight(s.Svc.Cfg.PublicURL, "/")
}

func (s *Server) mcpResourceURL() string {
	return s.publicBaseURL() + "/mcp"
}

func (s *Server) oauthResourceMetadataURL() string {
	return s.publicBaseURL() + "/.well-known/oauth-protected-resource"
}

func (s *Server) setMCPWWWAuthenticate(w http.ResponseWriter, errCode, desc string) {
	meta := s.oauthResourceMetadataURL()
	var parts []string
	parts = append(parts, `Bearer realm="meadow"`)
	parts = append(parts, `resource_metadata="`+meta+`"`)
	if errCode != "" {
		parts = append(parts, `error="`+errCode+`"`)
	}
	if desc != "" {
		parts = append(parts, `error_description="`+strings.ReplaceAll(desc, `"`, "'")+`"`)
	}
	w.Header().Set("WWW-Authenticate", strings.Join(parts, ", "))
}

func (s *Server) oauthCORS(w http.ResponseWriter, r *http.Request) {
	if o := r.Header.Get("Origin"); o != "" {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Add("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	}
}

func (s *Server) oauthProtectedResource(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	base := s.publicBaseURL()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"resource":                 s.mcpResourceURL(),
		"authorization_servers":    []string{base},
		"scopes_supported":         core.MCPOAuthScopes,
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) oauthAuthorizationServer(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	base := s.publicBaseURL()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"revocation_endpoint":                   base + "/oauth/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                      core.MCPOAuthScopes,
	})
}

func (s *Server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	if !s.Svc.Limiter.AllowStrict(r.Context(), "oauth-register:"+s.clientIP(r), 30, 60) {
		writeErr(w, &core.Error{Status: 429, Code: "rate_limited", Msg: "too many registration attempts"})
		return
	}
	var in struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&in); err != nil {
		writeErr(w, &core.Error{Status: 400, Msg: "invalid JSON"})
		return
	}
	c, secret, err := s.Svc.RegisterOAuthClient(r.Context(), in.ClientName, in.RedirectURIs, in.TokenEndpointAuthMethod)
	if err != nil {
		writeErr(w, err)
		return
	}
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
	if p.CodeChallengeMethod != "" && p.CodeChallengeMethod != "S256" {
		return p, &core.Error{Status: 400, Msg: "code_challenge_method must be S256"}
	}
	if p.Resource == "" {
		p.Resource = s.mcpResourceURL()
	}
	if p.Resource != s.mcpResourceURL() {
		return p, &core.Error{Status: 400, Msg: "invalid resource"}
	}
	c, err := s.Svc.GetOAuthClient(r.Context(), p.ClientID)
	if err != nil || c.Disabled {
		return p, &core.Error{Status: 400, Msg: "unknown client"}
	}
	if !s.Svc.OAuthRedirectOK(r.Context(), p.ClientID, p.RedirectURI) {
		return p, &core.Error{Status: 400, Msg: "invalid redirect_uri"}
	}
	return p, nil
}

func oauthScopesFromParam(scope string) []string {
	if scope == "" {
		return nil
	}
	return strings.Fields(scope)
}

func (s *Server) oauthAuthorizeGET(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	p, err := s.parseOAuthAuthParams(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	scopes := oauthScopesFromParam(p.Scope)
	principal, authErr := s.authenticate(r, Session)
	if authErr != nil {
		next := r.URL.RequestURI()
		http.Redirect(w, r, "/login?next="+url.QueryEscape(next), http.StatusFound)
		return
	}
	grant, grantErr := s.Svc.GetOAuthGrant(r.Context(), principal.UserID, p.ClientID)
	wsID := ""
	if grantErr == nil {
		wsID = deref(grant.WorkspaceID)
		want, _ := core.NormalizeOAuthScopes(scopesOrDefault(scopes))
		if scopesSubset(grant.Scopes, want) {
			code, err := s.issueAuthCode(r.Context(), grant.ID, principal.UserID, p, want, wsID)
			if err != nil {
				writeErr(w, err)
				return
			}
			http.Redirect(w, r, redirectWithCode(p.RedirectURI, code, p.State), http.StatusFound)
			return
		}
	}
	// Needs consent UI
	q := r.URL.Query()
	q.Set("oauth", "1")
	http.Redirect(w, r, "/oauth/consent?"+q.Encode(), http.StatusFound)
}

func scopesOrDefault(scopes []string) []string {
	if len(scopes) == 0 {
		return core.DefaultMCPOAuthScopes
	}
	out, err := core.NormalizeOAuthScopes(scopes)
	if err != nil {
		return core.DefaultMCPOAuthScopes
	}
	return out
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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// oauthAuthorizePOSTForm supports response_mode=form_post style clients (fields in body).
func (s *Server) oauthAuthorizePOSTForm(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	vals, _ := url.ParseQuery(string(b))
	r2 := r.Clone(r.Context())
	u := *r.URL
	q := u.Query()
	for k, v := range vals {
		if len(v) > 0 {
			q.Set(k, v[0])
		}
	}
	u.RawQuery = q.Encode()
	r2.URL = &u
	p, err := s.parseOAuthAuthParams(r2)
	if err != nil {
		writeErr(w, err)
		return
	}
	action := vals.Get("action")
	if action == "" {
		action = "allow"
	}
	loc, err := s.completeOAuthConsent(r, p, action, vals.Get("workspace_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	http.Redirect(w, r, loc, http.StatusFound)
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
	if action == "deny" {
		return redirectWithError(p.RedirectURI, "access_denied", p.State), nil
	}
	norm, err := core.NormalizeOAuthScopes(scopesOrDefault(oauthScopesFromParam(p.Scope)))
	if err != nil {
		return "", err
	}
	wsID := strings.TrimSpace(workspaceID)
	if wsID != "" {
		ws, err := s.Svc.GetWorkspace(r.Context(), wsID)
		if err != nil || !s.Svc.IsMember(r.Context(), ws.ID, principal.UserID) {
			return "", &core.Error{Status: 400, Msg: "invalid workspace"}
		}
		wsID = ws.ID
	} else {
		wss, _ := s.Svc.ListUserWorkspaces(r.Context(), principal.UserID)
		if len(wss) == 1 {
			wsID = wss[0].ID
		}
	}
	grantID, err := s.Svc.UpsertOAuthGrant(r.Context(), principal.UserID, p.ClientID, wsID, norm)
	if err != nil {
		return "", err
	}
	code, err := s.issueAuthCode(r.Context(), grantID, principal.UserID, p, norm, wsID)
	if err != nil {
		return "", err
	}
	return redirectWithCode(p.RedirectURI, code, p.State), nil
}

func (s *Server) issueAuthCode(ctx context.Context, grantID, userID string, p oauthAuthParams, scopes []string, workspaceID string) (string, error) {
	return s.Svc.IssueOAuthAuthCode(ctx, grantID, core.OAuthAuthCodeInput{
		ClientID: p.ClientID, RedirectURI: p.RedirectURI, Scopes: scopes, Resource: p.Resource,
		CodeChallenge: p.CodeChallenge, UserID: userID, WorkspaceID: workspaceID,
	})
}

func redirectWithCode(redirectURI, code, state string) string {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	q.Set("code", code)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func redirectWithError(redirectURI, errCode, state string) string {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	q.Set("error", errCode)
	if state != "" {
		q.Set("state", state)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) oauthToken(w http.ResponseWriter, r *http.Request) {
	s.oauthCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(204)
		return
	}
	clientID, clientSecret, body := s.parseOAuthTokenAuth(r)
	grantType := body.Get("grant_type")
	switch grantType {
	case "authorization_code":
		s.oauthTokenAuthCode(w, r, clientID, clientSecret, body)
	case "refresh_token":
		s.oauthTokenRefresh(w, r, clientID, clientSecret, body)
	default:
		writeErr(w, &core.Error{Status: 400, Msg: "unsupported grant_type"})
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
		writeErr(w, &core.Error{Status: 401, Msg: "invalid client"})
		return
	}
	red, err := s.Svc.RedeemOAuthAuthCode(r.Context(), body.Get("code"), clientID, body.Get("redirect_uri"), body.Get("code_verifier"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if body.Get("resource") != "" && body.Get("resource") != red.Resource {
		writeErr(w, &core.Error{Status: 400, Msg: "resource mismatch"})
		return
	}
	pair, err := s.Svc.IssueOAuthTokensFromCode(r.Context(), red)
	if err != nil {
		writeErr(w, err)
		return
	}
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
		writeErr(w, &core.Error{Status: 401, Msg: "invalid client"})
		return
	}
	pair, err := s.Svc.IssueOAuthTokensFromRefresh(r.Context(), body.Get("refresh_token"), clientID)
	if err != nil {
		writeErr(w, err)
		return
	}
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
	s.oauthCORS(w, r)
	clientID, secret, body := s.parseOAuthTokenAuth(r)
	if !s.oauthClientAuthOK(r.Context(), clientID, secret) {
		writeErr(w, &core.Error{Status: 401, Msg: "invalid client"})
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
	norm, err := core.NormalizeOAuthScopes(scopesOrDefault(oauthScopesFromParam(p.Scope)))
	if err != nil {
		return err
	}
	wss, _ := s.Svc.ListUserWorkspaces(c.R.Context(), c.P.UserID)
	workspaces := []map[string]string{}
	for _, w := range wss {
		workspaces = append(workspaces, map[string]string{"id": w.ID, "slug": w.Slug, "name": w.Name})
	}
	host := ""
	if u, err := url.Parse(p.RedirectURI); err == nil {
		host = u.Host
	}
	return c.OK(map[string]any{
		"client":        map[string]any{"id": client.ID, "name": client.Name},
		"redirect_host": host,
		"scopes":        scopeLabels(norm),
		"workspaces":    workspaces,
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
	client, secret, err := s.Svc.CreateOAuthClientManual(c.R.Context(), in.ID, in.Name, in.RedirectURIs, in.TokenEndpointAuthMethod, in.ClientSecret)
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
		if err := s.Svc.SetOAuthClientDisabled(c.R.Context(), c.Param("id"), *in.Disabled); err != nil {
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
	if err := s.Svc.DeleteOAuthClient(c.R.Context(), c.Param("id")); err != nil {
		return err
	}
	return c.OK(map[string]bool{"ok": true})
}
