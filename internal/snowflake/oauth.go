package snowflake

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OAuthClient exchanges refresh tokens for access tokens.
type OAuthClient struct {
	HTTP    *http.Client
	BaseURL func(account string) string
}

type oauthTokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// OAuthUserAuth uses a stored refresh token (per user) and OAuth client credentials.
type OAuthUserAuth struct {
	Account      string
	ClientID     string
	ClientSecret string
	Client       *OAuthClient
	LoadRefresh  func(ctx context.Context) (string, error)
	StoreRefresh func(ctx context.Context, refresh string) error

	mu      sync.Mutex
	access  string
	accessT time.Time
}

func (o *OAuthUserAuth) Header(ctx context.Context) (string, string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.access != "" && time.Now().Before(o.accessT) {
		return o.access, "OAUTH", nil
	}
	refresh, err := o.LoadRefresh(ctx)
	if err != nil || refresh == "" {
		return "", "", fmt.Errorf("no refresh token")
	}
	tr, err := o.Client.refresh(ctx, o.Account, o.ClientID, o.ClientSecret, refresh)
	if err != nil {
		return "", "", err
	}
	if tr.RefreshToken != "" && tr.RefreshToken != refresh && o.StoreRefresh != nil {
		_ = o.StoreRefresh(ctx, tr.RefreshToken)
	}
	o.access = tr.AccessToken
	o.accessT = time.Now().Add(time.Duration(max(tr.ExpiresIn-60, 60)) * time.Second)
	return o.access, "OAUTH", nil
}

func (c *OAuthClient) refresh(ctx context.Context, account, clientID, clientSecret, refresh string) (*oauthTokenResp, error) {
	base := c.BaseURL(account)
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/oauth/token-request", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, parseHTTPError(resp.StatusCode, b)
	}
	var tr oauthTokenResp
	if err := json.Unmarshal(b, &tr); err != nil {
		return nil, err
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("empty access token")
	}
	return &tr, nil
}

// ExchangeCode completes the authorization_code grant (OAuth callback).
func (c *OAuthClient) ExchangeCode(ctx context.Context, account, clientID, clientSecret, code, redirectURI, codeVerifier string) (*oauthTokenResp, error) {
	base := c.BaseURL(account)
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/oauth/token-request", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, parseHTTPError(resp.StatusCode, b)
	}
	var tr oauthTokenResp
	if err := json.Unmarshal(b, &tr); err != nil {
		return nil, err
	}
	if tr.RefreshToken == "" {
		return nil, fmt.Errorf("missing refresh token")
	}
	return &tr, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
