package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"golang.org/x/oauth2"
)

// OIDC single sign-on. Each workspace may configure its own issuer/client
// (stored encrypted); FLUTICS_OIDC_* provides a global fallback. Uses the
// authorization code flow with PKCE, state and nonce.

type oidcCache struct {
	mu sync.Mutex
	m  map[string]cachedProvider
}

type cachedProvider struct {
	p   *oidc.Provider
	iss string
	at  time.Time
}

func newOIDCCache() *oidcCache { return &oidcCache{m: map[string]cachedProvider{}} }

func (c *oidcCache) forget(key string) {
	c.mu.Lock()
	delete(c.m, key)
	c.mu.Unlock()
}

// clear drops every cached provider, for a change that affects which issuer a
// workspace falls back to as well as the instance slug.
func (c *oidcCache) clear() {
	c.mu.Lock()
	c.m = map[string]cachedProvider{}
	c.mu.Unlock()
}

func (s *Server) provider(r *http.Request, key, issuer string) (*oidc.Provider, error) {
	s.oidc.mu.Lock()
	cp, ok := s.oidc.m[key]
	s.oidc.mu.Unlock()
	if ok && cp.iss == issuer && time.Since(cp.at) < time.Hour {
		return cp.p, nil
	}
	// SSRF guard: discovery and JWKS fetches must not reach internal hosts.
	ctx := oidc.ClientContext(r.Context(), s.Svc.GuardedHTTPClient(r.Context(), 30*time.Second))
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	s.oidc.mu.Lock()
	s.oidc.m[key] = cachedProvider{p: p, iss: issuer, at: time.Now()}
	s.oidc.mu.Unlock()
	return p, nil
}

type ssoState struct {
	WS       string `json:"ws"`
	OrgID    string `json:"org_id,omitempty"`
	Next     string `json:"next,omitempty"`
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Exp      int64  `json:"exp"`
}

func marshalSSOState(st ssoState) ([]byte, error) { return json.Marshal(st) }

func unmarshalSSOState(b []byte, st *ssoState) error { return json.Unmarshal(b, st) }

func (s *Server) sign(b []byte) string {
	return s.signWith(s.Svc.Cfg.Secret, b)
}

func (s *Server) signWith(secret string, b []byte) string {
	m := hmac.New(sha256.New, []byte("sso-state:"+secret))
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) verifySSOSig(b []byte, sig string) bool {
	for _, sec := range s.Svc.Ring().HMACVerifySecrets() {
		if hmac.Equal([]byte(sig), []byte(s.signWith(sec, b))) {
			return true
		}
	}
	return false
}

func (s *Server) ssoFail(w http.ResponseWriter, r *http.Request, msg string) {
	q := "error=" + url.QueryEscape(msg)
	if n := SafeRedirectPath(r.URL.Query().Get("next")); n != "" {
		q += "&next=" + url.QueryEscape(n)
	}
	http.Redirect(w, r, "/login?"+q, http.StatusFound)
}

// idpFor resolves the IdP for a workspace slug. "_" (and any workspace that has
// no provider of its own) uses the instance provider that serves everyone.
func (s *Server) idpFor(r *http.Request, slug string) (*core.IdPConfig, *core.Workspace, error) {
	ctx := r.Context()
	if slug == core.InstanceSSOSlug {
		cfg, err := s.Svc.GetIdP(ctx, "", true)
		if err != nil {
			return nil, nil, err
		}
		if !cfg.Enabled || cfg.Issuer == "" || cfg.ClientID == "" {
			return nil, nil, core.ErrNotFound
		}
		return cfg, nil, nil
	}
	w, err := s.Svc.GetWorkspace(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := s.Svc.GetIdP(ctx, w.ID, true)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Enabled || cfg.Issuer == "" || cfg.ClientID == "" {
		// Fall back to the instance provider so every workspace shares one
		// sign-in instead of needing its own copy of the configuration.
		inst, ierr := s.Svc.GetIdP(ctx, "", true)
		if ierr == nil && inst.Enabled && inst.Issuer != "" && inst.ClientID != "" {
			return inst, w, nil
		}
		return nil, nil, core.ErrNotFound
	}
	return cfg, w, nil
}

func (s *Server) oauthConfig(r *http.Request, p *oidc.Provider, cfg *core.IdPConfig) *oauth2.Config {
	redir := strings.TrimRight(s.Svc.Cfg.PublicURL, "/") + "/sso/callback"
	if s.Svc.Cfg.Cell.Mode {
		redir = requestOrigin(s, r) + ssoBasePath(r) + "/callback"
	}
	return &oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: redir, Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}
}

func (s *Server) ssoLogin(w http.ResponseWriter, r *http.Request) {
	if !s.Svc.Limiter.AllowStrict(r.Context(), "sso:"+s.clientIP(r), 30, time.Minute) {
		http.Error(w, "too many requests", 429)
		return
	}
	slug := r.PathValue("ws")
	cfg, _, err := s.idpFor(r, slug)
	if err != nil {
		s.ssoFail(w, r, "Single sign-on is not configured for this workspace")
		return
	}
	p, err := s.provider(r, slug, cfg.Issuer)
	if err != nil {
		s.log.Error("oidc discovery", "issuer", cfg.Issuer, "err", err)
		s.ssoFail(w, r, "Could not reach the identity provider")
		return
	}
	st := ssoState{WS: slug, Next: SafeRedirectPath(r.URL.Query().Get("next")), State: auth.NewToken(""), Nonce: auth.NewToken(""), Verifier: oauth2.GenerateVerifier(), Exp: time.Now().Add(10 * time.Minute).Unix()}
	if s.Svc.Cfg.Cell.Mode {
		if ro, ok := core.RequestOrgFrom(r.Context()); ok {
			st.OrgID = ro.ID.String()
		}
	}
	b, _ := marshalSSOState(st)
	val := base64.RawURLEncoding.EncodeToString(b) + "." + s.sign(b)
	cookiePath := ssoBasePath(r)
	if !strings.HasSuffix(cookiePath, "/") {
		cookiePath += "/"
	}
	http.SetCookie(w, &http.Cookie{Name: "flutics_sso", Value: val, Path: cookiePath, HttpOnly: true, Secure: !s.Svc.Cfg.InsecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	u := s.oauthConfig(r, p, cfg).AuthCodeURL(st.State, oidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier))
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) ssoCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ck, err := r.Cookie("flutics_sso")
	if err != nil {
		s.ssoFail(w, r, "Sign-in session expired, try again")
		return
	}
	cookiePath := ssoBasePath(r)
	if !strings.HasSuffix(cookiePath, "/") {
		cookiePath += "/"
	}
	http.SetCookie(w, &http.Cookie{Name: "flutics_sso", Value: "", Path: cookiePath, MaxAge: -1, HttpOnly: true, Secure: !s.Svc.Cfg.InsecureCookies})
	raw, sig, _ := strings.Cut(ck.Value, ".")
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || !s.verifySSOSig(b, sig) {
		s.ssoFail(w, r, "Invalid sign-in state")
		return
	}
	var st ssoState
	if unmarshalSSOState(b, &st) != nil || time.Now().Unix() > st.Exp || r.URL.Query().Get("state") != st.State {
		s.ssoFail(w, r, "Invalid sign-in state")
		return
	}
	if s.Svc.Cfg.Cell.Mode {
		ro, ok := core.RequestOrgFrom(r.Context())
		if !ok || st.OrgID == "" || st.OrgID != ro.ID.String() {
			s.ssoFail(w, r, "Invalid sign-in state")
			return
		}
	}
	if e := r.URL.Query().Get("error"); e != "" {
		s.ssoFail(w, r, "Identity provider returned: "+e)
		return
	}
	cfg, ws, err := s.idpFor(r, st.WS)
	if err != nil {
		s.ssoFail(w, r, "Single sign-on is not configured")
		return
	}
	p, err := s.provider(r, st.WS, cfg.Issuer)
	if err != nil {
		s.ssoFail(w, r, "Could not reach the identity provider")
		return
	}
	oc := s.oauthConfig(r, p, cfg)
	// The token exchange posts the client_secret to the token endpoint, so it
	// must be guarded against SSRF just like discovery.
	ctx = oidc.ClientContext(ctx, s.Svc.GuardedHTTPClient(ctx, 30*time.Second))
	tok, err := oc.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		s.log.Error("oidc exchange", "err", err)
		s.ssoFail(w, r, "Could not complete sign-in")
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, rawID)
	if err != nil || idt.Nonce != st.Nonce {
		s.ssoFail(w, r, "Invalid identity token")
		return
	}
	var claims struct {
		Email             string `json:"email"`
		EmailVerified     *bool  `json:"email_verified"`
		PreferredUsername string `json:"preferred_username"`
		UPN               string `json:"upn"`
		Name              string `json:"name"`
	}
	idt.Claims(&claims)
	email := claims.Email
	if email == "" && strings.Contains(claims.PreferredUsername, "@") {
		email = claims.PreferredUsername
	}
	if email == "" {
		email = claims.UPN
	}
	if email == "" || (claims.EmailVerified != nil && !*claims.EmailVerified) {
		s.ssoFail(w, r, "Your identity provider did not return a verified email")
		return
	}
	u, err := s.Svc.FindUserByEmail(ctx, email)
	if err != nil {
		// The instance provider has no workspace of its own, so a new person
		// joins the default org; mapping rules then decide their workspaces.
		orgID := ""
		if ws != nil {
			orgID = ws.OrgID
		} else if s.Svc.Cfg.Cell.Mode {
			if ro, ok := core.RequestOrgFrom(ctx); ok {
				orgID = ro.ID.String()
			}
		} else if !cfg.JIT {
			s.ssoFail(w, r, "Your account has not been provisioned")
			return
		} else if orgID, err = s.Svc.DefaultOrgID(ctx); err != nil {
			s.ssoFail(w, r, "Could not create your account")
			return
		}
		if !cfg.JIT {
			s.ssoFail(w, r, "Your account has not been provisioned")
			return
		}
		if orgID == "" {
			s.ssoFail(w, r, "Could not create your account")
			return
		}
		u, err = s.Svc.CreateUser(ctx, orgID, email, claims.Name, "", "sso", nil)
		if err != nil {
			s.ssoFail(w, r, "Could not create your account")
			return
		}
		if s.Svc.Cfg.Cell.Mode {
			oid, err := org.ParseID(orgID)
			if err != nil {
				s.ssoFail(w, r, "Could not create your account")
				return
			}
			if err := s.Svc.EnsureOrgMember(ctx, oid, u.ID, "member"); err != nil {
				if e, ok := core.AsError(err); ok && e.Code == "quota_exceeded" {
					s.ssoFail(w, r, "This organization has reached its member limit")
					return
				}
				s.ssoFail(w, r, "Could not create your account")
				return
			}
		}
	}
	if u.Status != "active" {
		s.ssoFail(w, r, "This account is suspended")
		return
	}

	// IdP groups drive membership and roles through the instance rules, whether
	// the sign-in started from a workspace or the instance provider.
	groups := ssoGroupsFor(rawID, idt, cfg.GroupsClaim)

	dest := SafeRedirectPath(st.Next)
	if dest == "" {
		dest = "/"
	}
	if ws != nil {
		if !s.Svc.IsMember(ctx, ws.ID, u.ID) {
			// A rule may still grant the membership below, so only refuse when
			// nothing will: JIT is off and no mapping covers this person.
			if !cfg.Instance && !cfg.JIT && !s.Svc.IdPRulesSelect(ctx, u.ID, ws.ID) {
				s.ssoFail(w, r, "You are not a member of this workspace")
				return
			}
		}
		if dest == "/" {
			dest = "/w/" + ws.Slug
		}
	}
	if len(groups) > 0 || cfg.GroupsClaim != "" {
		granted, revoked, err := s.Svc.SetIdPGroupMembership(ctx, u.ID, groups)
		if err != nil {
			s.log.Error("idp role mapping", "err", err)
			s.ssoFail(w, r, "Could not sync group membership from your identity provider")
			return
		}
		if granted > 0 || revoked > 0 {
			s.Svc.Audit(ctx, wsIDOf(ws), u.ID, "", "auth.idp.roles", email, map[string]any{"granted": granted, "revoked": revoked})
		}
		// OIDC groups also stay visible as source=oidc workspace groups, so the
		// Groups page keeps reading the same way it did before mappings existed.
		if ws != nil && strings.TrimSpace(cfg.GroupsClaim) != "" {
			added, removed, err := s.Svc.SyncOIDCGroups(ctx, ws.ID, u.ID, groups)
			if err != nil {
				s.log.Error("oidc group sync", "err", err)
			} else if added > 0 || removed > 0 {
				s.Svc.Audit(ctx, ws.ID, u.ID, "", "auth.sso.groups", email, map[string]any{"added": added, "removed": removed})
			}
		}
	}
	if ws == nil {
		// Start the person in a workspace a rule just gave them, not an empty
		// shell.
		if w := s.Svc.FirstIdPWorkspace(ctx, u.ID); w != "" {
			dest = "/w/" + w
		}
		s.Svc.Audit(ctx, "", u.ID, "", "auth.sso", email, nil)
	} else {
		if !s.Svc.IsMember(ctx, ws.ID, u.ID) {
			if cfg.Instance {
				s.ssoFail(w, r, "You are not assigned to this workspace by your identity provider")
				return
			}
			// JIT was on and no rule granted a membership: keep the old
			// behaviour and provision a Member. Rules remain the only source of
			// the roles they manage.
			if !cfg.JIT {
				s.ssoFail(w, r, "You are not a member of this workspace")
				return
			}
			if !s.Svc.IdPRulesSelect(ctx, u.ID, ws.ID) {
				s.Svc.AddMember(ctx, ws.ID, u.ID, "sso")
				s.Svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{s.Svc.BuiltinRoleID(ctx, "Member")})
			}
		}
		s.Svc.Audit(ctx, ws.ID, u.ID, "", "auth.sso", email, nil)
	}
	rawSess, _, err := s.Svc.CreateSession(ctx, u.ID, s.clientIP(r), r.UserAgent())
	if err != nil {
		s.ssoFail(w, r, "Could not create a session")
		return
	}
	s.setSessionCookie(w, rawSess, int(core.SessionTTL.Seconds()))
	http.Redirect(w, r, dest, http.StatusFound)
}

func wsIDOf(w *core.Workspace) string {
	if w == nil {
		return ""
	}
	return w.ID
}

// ssoGroupsFor reads the configured groups claim from the raw ID token, falling
// back to the verified claim set.
func ssoGroupsFor(rawID string, idt *oidc.IDToken, claim string) []string {
	claim = strings.TrimSpace(claim)
	if claim == "" {
		return nil
	}
	groups := jwtClaimStrings(rawID, claim)
	if len(groups) > 0 {
		return groups
	}
	var anyClaims map[string]any
	if err := idt.Claims(&anyClaims); err != nil {
		return nil
	}
	return ssoGroupsClaim(anyClaims, claim)
}

func jwtClaimStrings(rawID, claim string) []string {
	parts := strings.Split(rawID, ".")
	if len(parts) < 2 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	rb, ok := m[claim]
	if !ok {
		return nil
	}
	var ss []string
	if json.Unmarshal(rb, &ss) == nil && len(ss) > 0 {
		return ss
	}
	var one string
	if json.Unmarshal(rb, &one) == nil && one != "" {
		return []string{one}
	}
	return nil
}

func ssoGroupsClaim(extra map[string]any, claim string) []string {
	v, ok := extra[claim]
	if !ok {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var ss []string
	if json.Unmarshal(b, &ss) == nil && len(ss) > 0 {
		return ss
	}
	var one string
	if json.Unmarshal(b, &one) == nil && one != "" {
		return []string{one}
	}
	return nil
}
