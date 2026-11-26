package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/jackc/pgx/v5"
)

const cliCodeTTL = 2 * time.Minute

type cliAuthorization struct {
	userID    string
	challenge string
}

var cliAuthorizeTemplate = template.Must(template.New("cli-authorize").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Authorize Flutics CLI</title>
<style>body{font:16px system-ui,sans-serif;max-width:32rem;margin:10vh auto;padding:0 1rem;color:#202124}button{font:inherit;padding:.6rem 1rem}</style>
<h1>Authorize the Flutics CLI?</h1>
<p>Signed in as {{.Email}}. The CLI will receive an API token for your account.</p>
<form method="post" action="/cli/authorize">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
<input type="hidden" name="state" value="{{.State}}">
<input type="hidden" name="code_challenge" value="{{.Challenge}}">
<button type="submit">Authorize</button>
</form></html>`))

func (s *Server) cliAuthorizePage(c *Ctx) error {
	p, err := s.authenticate(c.R, Session)
	if err != nil {
		next := c.R.URL.RequestURI()
		if s.Svc.Cfg.Cell.Mode {
			if ro, ok := core.RequestOrgFrom(c.R.Context()); ok {
				if p, ok := cell.SafeReturnPath(next); ok {
					loc := centralLoginURL(s.Svc.Cfg.Cell.CPIssuer, string(ro.Slug), p)
					http.Redirect(c.W, c.R, loc, http.StatusFound)
					return nil
				}
			}
		}
		http.Redirect(c.W, c.R, "/login?next="+url.QueryEscape(next), http.StatusFound)
		return nil
	}
	redirectURI := c.R.URL.Query().Get("redirect_uri")
	state := c.R.URL.Query().Get("state")
	challenge := c.R.URL.Query().Get("code_challenge")
	if !validCLIRedirectURI(redirectURI) || len(state) < 20 || len(state) > 256 || !core.ValidatePKCEChallenge(challenge) {
		return &core.Error{Status: http.StatusBadRequest, Msg: "invalid CLI authorization request"}
	}
	u, err := s.Svc.GetUser(c.R.Context(), p.UserID)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.W.Header().Set("Cache-Control", "no-store")
	// form-action is enforced across the redirect chain of a form submission, so
	// the POST to /cli/authorize followed by the 302 to the loopback callback
	// needs that loopback origin allowed here. redirectURI is already validated
	// to be http://127.0.0.1:PORT/callback, so only that origin is added.
	c.W.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' "+loopbackOrigin(redirectURI)+"; frame-ancestors 'none'; base-uri 'none'")
	return cliAuthorizeTemplate.Execute(c.W, map[string]string{
		"Email": u.Email, "CSRF": p.Session.CSRF, "RedirectURI": redirectURI,
		"State": state, "Challenge": challenge,
	})
}

func (s *Server) cliAuthorizeApprove(c *Ctx) error {
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, 8<<10)
	if err := c.R.ParseForm(); err != nil {
		return &core.Error{Status: http.StatusBadRequest, Msg: "invalid authorization request"}
	}
	if !s.originAllowed(c.R) {
		return &core.Error{Status: http.StatusForbidden, Msg: "cross-origin request rejected"}
	}
	ck, err := c.R.Cookie(sessionCookie)
	if err != nil {
		return &core.Error{Status: http.StatusUnauthorized, Msg: "authentication required"}
	}
	sess, err := s.Svc.SessionByToken(c.R.Context(), ck.Value)
	if err != nil {
		return &core.Error{Status: http.StatusUnauthorized, Msg: "session expired"}
	}
	if subtle.ConstantTimeCompare([]byte(c.R.PostForm.Get("csrf")), []byte(sess.CSRF)) != 1 {
		return &core.Error{Status: http.StatusForbidden, Msg: "missing or invalid CSRF token"}
	}
	redirectURI := c.R.PostForm.Get("redirect_uri")
	state := c.R.PostForm.Get("state")
	challenge := c.R.PostForm.Get("code_challenge")
	if !validCLIRedirectURI(redirectURI) || len(state) < 20 || len(state) > 256 || !core.ValidatePKCEChallenge(challenge) {
		return &core.Error{Status: http.StatusBadRequest, Msg: "invalid CLI authorization request"}
	}
	code, err := auth.NewURLToken(32)
	if err != nil {
		return err
	}
	if _, err := s.Svc.DB.Exec(c.R.Context(), `delete from flutics.cli_authorization_codes where expires_at <= now()`); err != nil {
		return err
	}
	if _, err := s.Svc.DB.Exec(c.R.Context(), `insert into flutics.cli_authorization_codes(code_hash, user_id, code_challenge, expires_at, org_id)
		values ($1, $2, $3, $4, $5)`, auth.HashToken(code), sess.UserID, challenge, time.Now().Add(cliCodeTTL), sess.OrgID); err != nil {
		return err
	}

	redirect, _ := url.Parse(redirectURI)
	q := redirect.Query()
	q.Set("code", code)
	q.Set("state", state)
	redirect.RawQuery = q.Encode()
	c.W.Header().Set("Cache-Control", "no-store")
	http.Redirect(c.W, c.R, redirect.String(), http.StatusFound)
	return nil
}

func (s *Server) cliExchange(c *Ctx) error {
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	var authz cliAuthorization
	err := s.Svc.DB.QueryRow(c.R.Context(), `delete from flutics.cli_authorization_codes where code_hash = $1 and expires_at > now() returning user_id::text, code_challenge`, auth.HashToken(in.Code)).Scan(&authz.userID, &authz.challenge)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !pkceMatches(authz.challenge, in.Verifier) {
		return &core.Error{Status: http.StatusBadRequest, Msg: "invalid or expired authorization code"}
	}
	if err != nil {
		return err
	}
	raw, token, err := s.Svc.CreateAPIToken(c.R.Context(), authz.userID, "", "flutics CLI", []string{"*"}, 90)
	if err != nil {
		return err
	}
	u, err := s.Svc.GetUser(c.R.Context(), authz.userID)
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	return c.OK(map[string]any{"token": raw, "info": token, "user": u})
}

// loopbackOrigin returns the scheme://host:port of a validated CLI redirect URI,
// for the form-action directive. It is only called after validation.
func loopbackOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func validCLIRedirectURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Path != "/callback" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || ip.To4() == nil {
		return false
	}
	p, err := strconv.Atoi(u.Port())
	return err == nil && p > 0 && p <= 65535
}

func validCLIVerifier(verifier string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, r := range verifier {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-._~", r)) {
			return false
		}
	}
	return true
}

func pkceMatches(challenge, verifier string) bool {
	if !validCLIVerifier(verifier) || !core.ValidatePKCEChallenge(challenge) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(challenge), []byte(got)) == 1
}
