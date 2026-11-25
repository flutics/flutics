package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/flutics/flutics/internal/core"
)

// ShellConfig is the unauthenticated shell bootstrap payload.
type ShellConfig struct {
	CentralLoginURL string `json:"central_login_url"`
	OrgSlug         string `json:"org_slug"`
}

func (c *Client) ShellConfig() (ShellConfig, error) {
	var out ShellConfig
	err := c.Do("GET", "/api/v1/public/shell-config", nil, &out)
	return out, err
}

// OAuthProtectedResource returns the MCP resource URL for this org/instance.
func (c *Client) OAuthProtectedResource() (resource string, err error) {
	var meta map[string]any
	if err = c.Do("GET", "/.well-known/oauth-protected-resource/mcp", nil, &meta); err != nil {
		return "", err
	}
	resource, _ = meta["resource"].(string)
	if resource == "" {
		return "", fmt.Errorf("oauth protected-resource metadata missing resource")
	}
	return resource, nil
}

// RegisterOAuthCLIClient performs dynamic client registration for the CLI loopback flow.
func (c *Client) RegisterOAuthCLIClient(redirectURI string) (clientID string, err error) {
	var out map[string]any
	err = c.Do("POST", "/oauth/register", map[string]any{
		"client_name":                "Flutics CLI",
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": "none",
	}, &out)
	if err != nil {
		return "", err
	}
	clientID, _ = out["client_id"].(string)
	if clientID == "" {
		return "", fmt.Errorf("oauth registration returned no client_id")
	}
	return clientID, nil
}

// ExchangeOAuthCode trades an authorization code for access and refresh tokens.
func (c *Client) ExchangeOAuthCode(clientID, code, redirectURI, verifier, resource string) (access, refresh string, err error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", clientID)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	form.Set("resource", resource)
	req, err := http.NewRequest(http.MethodPost, c.URL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out map[string]any
	if err := c.do(req, &out); err != nil {
		return "", "", err
	}
	access, _ = out["access_token"].(string)
	refresh, _ = out["refresh_token"].(string)
	if access == "" {
		return "", "", fmt.Errorf("token response missing access_token")
	}
	return access, refresh, nil
}

// RefreshOAuthAccessToken uses a refresh token to mint a new access token.
func (c *Client) RefreshOAuthAccessToken(clientID, refresh string) (access, newRefresh string, err error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refresh)
	req, err := http.NewRequest(http.MethodPost, c.URL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out map[string]any
	if err := c.do(req, &out); err != nil {
		return "", "", err
	}
	access, _ = out["access_token"].(string)
	newRefresh, _ = out["refresh_token"].(string)
	if newRefresh == "" {
		newRefresh = refresh
	}
	if access == "" {
		return "", "", fmt.Errorf("refresh response missing access_token")
	}
	return access, newRefresh, nil
}

// CLIOAuthScopeParam returns the space-separated scope string for CLI login.
func CLIOAuthScopeParam() string { return strings.Join(core.CLIOAuthScopes, " ") }

// InviteUser adds a user to the workspace (cell mode returns enrollment_url).
func (c *Client) InviteUser(w, email, name, roleID string) (map[string]any, error) {
	body := map[string]any{"email": email}
	if name != "" {
		body["name"] = name
	}
	if roleID != "" {
		body["roles"] = []string{roleID}
	}
	var out map[string]any
	return out, c.Do("POST", ws(w)+"/users", body, &out)
}

// WorkspaceUsers lists workspace members.
func (c *Client) WorkspaceUsers(w string) ([]map[string]any, error) {
	var out []map[string]any
	return out, c.Do("GET", ws(w)+"/users", nil, &out)
}

// WorkspaceRoles lists roles in a workspace (for resolving --role).
func (c *Client) WorkspaceRoles(w string) ([]map[string]any, error) {
	var out []map[string]any
	return out, c.Do("GET", ws(w)+"/roles", nil, &out)
}

// DecodeAPIErrorMessage extracts a server message from an API error body.
func DecodeAPIErrorMessage(body map[string]any) string {
	if body == nil {
		return ""
	}
	switch v := body["error"].(type) {
	case string:
		return v
	case map[string]any:
		if m, ok := v["message"].(string); ok {
			return m
		}
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// HumanAPIStatus maps HTTP status to a short CLI hint.
func HumanAPIStatus(status int) string {
	switch status {
	case 401:
		return "not authenticated"
	case 403:
		return "permission denied"
	case 404:
		return "not found"
	default:
		return http.StatusText(status)
	}
}

// ReadJSONBody reads a limited JSON object from a response (tests).
func ReadJSONBody(r io.Reader, out any) error {
	return json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(out)
}
