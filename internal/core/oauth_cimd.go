package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	oauthCIMDMaxBody     = 5 << 10
	oauthCIMDTimeout     = 10 * time.Second
	oauthCIMDCacheTTL    = 5 * time.Minute
	oauthCIMDNegCacheTTL = 30 * time.Second
	maxOAuthCIMDURILen   = 2000
	oauthGrantAuthCode   = "authorization_code"
	oauthAuthMethodNone  = "none"
	oauthAuthMethodPKJWT = "private_key_jwt"
)

type cimdCacheEntry struct {
	client *OAuthClient
	exp    time.Time
}

type cimdNegEntry struct {
	err error
	exp time.Time
}

var oauthCIMDCache sync.Map // url -> cimdCacheEntry
var oauthCIMDNegCache sync.Map

// IsOAuthCIMDClientID reports whether client_id is an HTTPS client metadata document URL.
func IsOAuthCIMDClientID(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > maxOAuthCIMDURILen || strings.HasPrefix(id, "flt_") {
		return false
	}
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Path == "" || u.Path == "/" {
		return false
	}
	return true
}

func (s *Service) oauthClientFromCIMD(ctx context.Context, clientIDURL string) (*OAuthClient, error) {
	clientIDURL = strings.TrimSpace(clientIDURL)
	if !IsOAuthCIMDClientID(clientIDURL) {
		return nil, ErrNotFound
	}
	cacheKey, err := cimdCacheKey(ctx, clientIDURL)
	if err != nil {
		return nil, err
	}
	if e, ok := oauthCIMDCache.Load(cacheKey); ok {
		ent := e.(cimdCacheEntry)
		if time.Now().Before(ent.exp) {
			return s.finalizeCIMDClient(ctx, ent.client)
		}
		oauthCIMDCache.Delete(cacheKey)
	}
	if e, ok := oauthCIMDNegCache.Load(cacheKey); ok {
		neg := e.(cimdNegEntry)
		if time.Now().Before(neg.exp) {
			return nil, neg.err
		}
		oauthCIMDNegCache.Delete(cacheKey)
	}
	meta, err := s.fetchOAuthCIMD(ctx, clientIDURL)
	if err != nil {
		s.cacheCIMDFailure(cacheKey, err)
		return nil, err
	}
	authMethod, name, err := validateCIMDClientMetadata(clientIDURL, meta)
	if err != nil {
		s.cacheCIMDFailure(cacheKey, err)
		return nil, err
	}
	c := &OAuthClient{
		ID:                      clientIDURL,
		Name:                    name,
		RedirectURIs:            meta.RedirectURIs,
		TokenEndpointAuthMethod: authMethod,
		Disabled:                false,
		Manual:                  false,
		HasSecret:               false,
		CreatedAt:               time.Now().UTC(),
	}
	oauthCIMDNegCache.Delete(cacheKey)
	oauthCIMDCache.Store(cacheKey, cimdCacheEntry{client: c, exp: time.Now().Add(oauthCIMDCacheTTL)})
	return s.finalizeCIMDClient(ctx, c)
}

func cimdCacheKey(ctx context.Context, clientIDURL string) (string, error) {
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return "", err
	}
	return orgID + "\x1f" + strings.TrimSpace(clientIDURL), nil
}

func (s *Service) finalizeCIMDClient(ctx context.Context, c *OAuthClient) (*OAuthClient, error) {
	if err := s.ensureCIMDClientPersisted(ctx, c); err != nil {
		return nil, err
	}
	if row, err := s.oauthClientRowByID(ctx, c.ID); err == nil {
		c.Disabled = row.Disabled
		if row.Disabled {
			return nil, ErrNotFound
		}
	}
	return c, nil
}

func (s *Service) oauthClientRowByID(ctx context.Context, id string) (*OAuthClient, error) {
	c := &OAuthClient{}
	err := s.DB.QueryRow(ctx, `select id, name, redirect_uris, token_endpoint_auth_method, disabled, manual, secret_hash is not null, created_at
		from flutics.oauth_clients where id = $1`, id).Scan(
		&c.ID, &c.Name, &c.RedirectURIs, &c.TokenEndpointAuthMethod, &c.Disabled, &c.Manual, &c.HasSecret, &c.CreatedAt)
	if err != nil {
		return nil, ErrNotFound
	}
	return c, nil
}

// InvalidateOAuthCIMDCache drops cached metadata for a client metadata URL in the request org.
func InvalidateOAuthCIMDCache(ctx context.Context, clientIDURL string) {
	if clientIDURL == "" {
		return
	}
	if key, err := cimdCacheKey(ctx, clientIDURL); err == nil {
		oauthCIMDCache.Delete(key)
		oauthCIMDNegCache.Delete(key)
	}
}

// ensureCIMDClientPersisted upserts the ephemeral CIMD client so grants and tokens satisfy FK constraints.
func (s *Service) ensureCIMDClientPersisted(ctx context.Context, c *OAuthClient) error {
	if c == nil || !IsOAuthCIMDClientID(c.ID) {
		return nil
	}
	orgID, err := oauthOrgID(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.oauth_clients(id, name, redirect_uris, token_endpoint_auth_method, secret_hash, manual, org_id)
		values ($1,$2,$3,$4,null,false,$5)
		on conflict (org_id, id) do update set
			name = excluded.name,
			redirect_uris = excluded.redirect_uris,
			token_endpoint_auth_method = excluded.token_endpoint_auth_method`,
		c.ID, c.Name, c.RedirectURIs, c.TokenEndpointAuthMethod, orgID)
	return err
}

func (s *Service) cacheCIMDFailure(cacheKey string, err error) {
	oauthCIMDNegCache.Store(cacheKey, cimdNegEntry{err: err, exp: time.Now().Add(oauthCIMDNegCacheTTL)})
}

// validateCIMDClientMetadata applies CIMD policy: public client (token endpoint auth none) + PKCE; ignore jwks_uri and unknown grant types.
func validateCIMDClientMetadata(docURL string, meta *OAuthCIMDMetadata) (authMethod string, name string, err error) {
	if strings.TrimSpace(meta.ClientID) != docURL {
		return "", "", oauthErrf(400, "invalid_client", "client_id in metadata document must match the document URL")
	}
	name = sanitizeOAuthClientName(meta.ClientName)
	if name == "" {
		name = "MCP client"
	}
	if len(meta.RedirectURIs) == 0 {
		return "", "", oauthErrf(400, "invalid_client_metadata", "redirect_uris is required")
	}
	if len(meta.RedirectURIs) > maxOAuthRedirectURIs {
		return "", "", oauthErrf(400, "invalid_client_metadata", "too many redirect_uris")
	}
	for _, u := range meta.RedirectURIs {
		if !ValidRedirectURI(u) {
			return "", "", oauthErrf(400, "invalid_redirect_uri", "invalid redirect_uri %q", u)
		}
	}
	if !cimdGrantIncludes(meta.GrantTypes, oauthGrantAuthCode) {
		return "", "", oauthErrf(400, "invalid_client_metadata", "grant_types must include authorization_code")
	}
	authMethod, err = cimdTokenEndpointAuthMethod(meta.TokenEndpointAuthMethod, meta.TokenEndpointAuthMethodsSupported)
	if err != nil {
		return "", "", err
	}
	return authMethod, name, nil
}

func cimdGrantIncludes(grants []string, want string) bool {
	for _, g := range grants {
		if strings.TrimSpace(g) == want {
			return true
		}
	}
	return false
}

func cimdTokenEndpointAuthMethod(declared string, supported []string) (string, error) {
	declared = strings.TrimSpace(declared)
	if declared == "" {
		declared = oauthAuthMethodNone
	}
	hasNone := declared == oauthAuthMethodNone || cimdAuthMethodListed(supported, oauthAuthMethodNone)
	switch declared {
	case oauthAuthMethodNone:
		return oauthAuthMethodNone, nil
	case oauthAuthMethodPKJWT:
		if hasNone {
			return oauthAuthMethodNone, nil
		}
		return "", oauthErrf(400, "invalid_client_metadata", "token_endpoint_auth_method not supported")
	case "client_secret_post", "client_secret_basic":
		return "", oauthErrf(400, "invalid_client_metadata", "token_endpoint_auth_method not supported")
	default:
		return "", oauthErrf(400, "invalid_client_metadata", "invalid token_endpoint_auth_method")
	}
}

func cimdAuthMethodListed(supported []string, method string) bool {
	for _, m := range supported {
		if strings.TrimSpace(m) == method {
			return true
		}
	}
	return false
}

// OAuthCIMDMetadata is the subset of fields read from a client metadata document.
type OAuthCIMDMetadata struct {
	ClientID                          string   `json:"client_id"`
	ClientName                        string   `json:"client_name"`
	RedirectURIs                      []string `json:"redirect_uris"`
	TokenEndpointAuthMethod           string   `json:"token_endpoint_auth_method"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	GrantTypes                        []string `json:"grant_types"`
}

func (s *Service) fetchOAuthCIMD(ctx context.Context, docURL string) (*OAuthCIMDMetadata, error) {
	if s.OAuthCIMDFetch != nil {
		return s.OAuthCIMDFetch(ctx, docURL)
	}
	dial, err := s.dialPermitPatterns(ctx)
	if err != nil {
		return nil, err
	}
	client := oauthCIMDHTTPClient(dial)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, docURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, oauthErrf(502, "invalid_client", "could not fetch client metadata document")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, oauthErrf(400, "invalid_client", "client metadata document returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, oauthCIMDMaxBody+1))
	if err != nil {
		return nil, oauthErrf(502, "invalid_client", "could not read client metadata document")
	}
	if len(body) > oauthCIMDMaxBody {
		return nil, oauthErrf(400, "invalid_client_metadata", "client metadata document is too large")
	}
	var meta OAuthCIMDMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return nil, oauthErrf(400, "invalid_client_metadata", "client metadata document is not valid JSON")
	}
	return &meta, nil
}

// OAuthCIMDLogReason maps a CIMD lookup error to a short log label (not for HTTP responses).
func OAuthCIMDLogReason(err error) string {
	if e, ok := AsError(err); ok {
		msg := e.Msg
		switch {
		case strings.Contains(msg, "must match the document URL"):
			return "client_id_mismatch"
		case strings.Contains(msg, "grant_types must"):
			return "grant_missing"
		case strings.Contains(msg, "token_endpoint_auth"):
			return "auth_method_unsupported"
		case strings.Contains(msg, "invalid redirect_uri"):
			return "redirect_uri_not_listed"
		case strings.Contains(msg, "redirect_uris is required"), strings.Contains(msg, "too many redirect_uris"):
			return "redirect_uri_not_listed"
		case strings.Contains(msg, "returned HTTP"):
			return "fetch_status"
		case strings.Contains(msg, "could not fetch"):
			return "fetch_failed"
		case strings.Contains(msg, "could not read"):
			return "fetch_read_failed"
		case strings.Contains(msg, "too large"):
			return "document_too_large"
		case strings.Contains(msg, "not valid JSON"):
			return "invalid_json"
		}
	}
	return "cimd_invalid"
}

func oauthCIMDHTTPClient(dialPatterns []string) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Timeout: oauthCIMDTimeout,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ips, err := lookupWebhookIPs(ctx, host)
				if err != nil {
					return nil, err
				}
				ip, err := chooseDialIP(ips, dialPatterns)
				if err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			},
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: oauthCIMDTimeout,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return errf(502, "client metadata fetch stopped after redirects")
			}
			if req.URL.Scheme != "https" {
				return errf(400, "client metadata redirect must stay on HTTPS")
			}
			return nil
		},
	}
}
