package main

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/client"
)

type oauthCallback struct {
	code string
	err  error
}

// oauthBrowserLogin uses the org OAuth authorization server (PKCE + refresh token).
func oauthBrowserLogin(cfg *client.Config) (access, refresh, clientID string, err error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", "", fmt.Errorf("start local oauth callback listener: %w", err)
	}
	defer listener.Close()

	state, err := auth.NewURLToken(32)
	if err != nil {
		return "", "", "", err
	}
	verifier, err := auth.NewURLToken(32)
	if err != nil {
		return "", "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	redirectURI := "http://" + listener.Addr().String() + "/callback"

	api := client.New(cfg)
	api.Token = ""
	resource, err := api.OAuthProtectedResource()
	if err != nil {
		return "", "", "", err
	}
	clientID, err = api.RegisterOAuthCLIClient(redirectURI)
	if err != nil {
		return "", "", "", err
	}

	callbacks := make(chan oauthCallback, 1)
	mux := http.NewServeMux()
	expectedIss := strings.TrimRight(cfg.URL, "/")
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "Invalid OAuth state.", http.StatusBadRequest)
			return
		}
		if err := validateOAuthCallbackIss(q, expectedIss); err != nil {
			callbacks <- oauthCallback{err: err}
			http.Error(w, "Authorization failed.", http.StatusBadRequest)
			return
		}
		if errCode := q.Get("error"); errCode != "" {
			desc := q.Get("error_description")
			if desc != "" {
				errCode = errCode + ": " + desc
			}
			callbacks <- oauthCallback{err: fmt.Errorf("oauth authorization denied: %s", errCode)}
			http.Error(w, "Authorization failed.", http.StatusBadRequest)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			callbacks <- oauthCallback{err: errors.New("authorization response did not contain a code")}
			http.Error(w, "Authorization failed.", http.StatusBadRequest)
			return
		}
		select {
		case callbacks <- oauthCallback{code: code}:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("Flutics CLI authorized. You can close this tab.\n"))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer server.Close()

	authURL, err := url.Parse(strings.TrimRight(cfg.URL, "/") + "/oauth/authorize")
	if err != nil {
		return "", "", "", err
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("scope", client.CLIOAuthScopeParam())
	q.Set("resource", resource)
	authURL.RawQuery = q.Encode()

	opened, err := openBrowser(authURL.String())
	if err != nil {
		return "", "", "", err
	}
	if !opened {
		return "", "", "", errors.New("no browser available; use `flutics login --token <token>`")
	}
	fmt.Fprintln(os.Stderr, "Waiting for browser authorization (sign in on the org host if prompted)…")
	select {
	case result := <-callbacks:
		if result.err != nil {
			return "", "", "", result.err
		}
		access, refresh, err = api.ExchangeOAuthCode(clientID, result.code, redirectURI, verifier, resource)
		return access, refresh, clientID, err
	case <-time.After(5 * time.Minute):
		return "", "", "", errors.New("oauth login timed out")
	}
}

func hostedOrgLogin(cfg *client.Config) bool {
	api := client.New(cfg)
	api.Token = ""
	sc, err := api.ShellConfig()
	if err != nil {
		return strings.HasPrefix(strings.ToLower(cfg.URL), "https://")
	}
	return sc.CentralLoginURL != ""
}
