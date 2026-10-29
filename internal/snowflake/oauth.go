package snowflake

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// OAuthClient exchanges refresh tokens for access tokens.
type OAuthClient struct {
	HTTP             *http.Client
	BaseURL          func(account string) string
	MaxResponseBytes int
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
	Flight       *OAuthTokenFlight

	mu      sync.Mutex
	access  string
	accessT time.Time
}

// OAuthTokenFlight deduplicates concurrent refresh for the same user+connection.
type OAuthTokenFlight struct {
	g singleflight.Group
}

func (f *OAuthTokenFlight) key(userKey string) string { return userKey }

func (o *OAuthUserAuth) Header(ctx context.Context) (string, string, error) {
	o.mu.Lock()
	if o.access != "" && time.Now().Before(o.accessT) {
		t := o.access
		o.mu.Unlock()
		return t, "OAUTH", nil
	}
	o.mu.Unlock()
	flight := o.Flight
	if flight == nil {
		flight = &OAuthTokenFlight{}
	}
	userKey := oauthUserKey(ctx)
	_, err, _ := flight.g.Do(flight.key(userKey), func() (any, error) {
		return o.refreshLocked(ctx)
	})
	if err != nil {
		return "", "", err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.access == "" {
		return "", "", fmt.Errorf("empty access token")
	}
	return o.access, "OAUTH", nil
}

type oauthCtxKey struct{}

// WithOAuthUserKey tags ctx for OAuth token singleflight (userID|connectionID).
func WithOAuthUserKey(ctx context.Context, userID, connectionID string) context.Context {
	return context.WithValue(ctx, oauthCtxKey{}, userID+"|"+connectionID)
}

func oauthUserKey(ctx context.Context) string {
	if v, ok := ctx.Value(oauthCtxKey{}).(string); ok && v != "" {
		return v
	}
	return "anon"
}

func (o *OAuthUserAuth) refreshLocked(ctx context.Context) (struct{}, error) {
	o.mu.Lock()
	if o.access != "" && time.Now().Before(o.accessT) {
		o.mu.Unlock()
		return struct{}{}, nil
	}
	o.mu.Unlock()
	refresh, err := o.LoadRefresh(ctx)
	if err != nil || refresh == "" {
		return struct{}{}, fmt.Errorf("no refresh token")
	}
	tr, err := o.Client.refresh(ctx, o.Account, o.ClientID, o.ClientSecret, refresh)
	if err != nil {
		return struct{}{}, err
	}
	if tr.RefreshToken != "" && tr.RefreshToken != refresh && o.StoreRefresh != nil {
		if err := o.StoreRefresh(ctx, tr.RefreshToken); err != nil {
			return struct{}{}, fmt.Errorf("store refresh token: %w", err)
		}
	}
	o.mu.Lock()
	o.access = tr.AccessToken
	o.accessT = time.Now().Add(time.Duration(max(tr.ExpiresIn-60, 60)) * time.Second)
	o.mu.Unlock()
	return struct{}{}, nil
}

func (c *OAuthClient) readBody(resp *http.Response) ([]byte, error) {
	max := c.MaxResponseBytes
	if max <= 0 {
		max = DefaultMaxResponseBytes
	}
	return ReadResponseBody(resp.Body, max)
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
	b, err := c.readBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, parseOAuthHTTPError(resp.StatusCode, b)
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
	b, err := c.readBody(resp)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, parseOAuthHTTPError(resp.StatusCode, b)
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

func parseOAuthHTTPError(status int, b []byte) error {
	b = trimBOM(b)
	var oauth struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &oauth) == nil && oauth.Error != "" {
		return MapOAuthTokenError(status, oauth.Error, oauth.Message)
	}
	msg := safeHTTPMessage(status, b)
	return MapOAuthTokenError(status, "", msg)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
