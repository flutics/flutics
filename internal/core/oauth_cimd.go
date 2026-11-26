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
	oauthCIMDMaxBody   = 5 << 10
	oauthCIMDTimeout   = 10 * time.Second
	oauthCIMDCacheTTL  = 5 * time.Minute
	maxOAuthCIMDURILen = 2000
)

type cimdCacheEntry struct {
	client *OAuthClient
	exp    time.Time
}

var oauthCIMDCache sync.Map // url -> cimdCacheEntry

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
	if e, ok := oauthCIMDCache.Load(clientIDURL); ok {
		ent := e.(cimdCacheEntry)
		if time.Now().Before(ent.exp) {
			return ent.client, nil
		}
		oauthCIMDCache.Delete(clientIDURL)
	}
	meta, err := s.fetchOAuthCIMD(ctx, clientIDURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(meta.ClientID) != clientIDURL {
		return nil, oauthErrf(400, "invalid_client", "client_id in metadata document must match the document URL")
	}
	name, err := validateDCRInput(meta.ClientName, meta.RedirectURIs, meta.TokenEndpointAuthMethod)
	if err != nil {
		return nil, err
	}
	authMethod := strings.TrimSpace(meta.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = "none"
	}
	c := &OAuthClient{
		ID:                      clientIDURL,
		Name:                    name,
		RedirectURIs:            meta.RedirectURIs,
		TokenEndpointAuthMethod: authMethod,
		Disabled:                false,
		Manual:                  false,
		HasSecret:               authMethod != "none",
		CreatedAt:               time.Now().UTC(),
	}
	oauthCIMDCache.Store(clientIDURL, cimdCacheEntry{client: c, exp: time.Now().Add(oauthCIMDCacheTTL)})
	return c, nil
}

type oauthCIMDMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

func (s *Service) fetchOAuthCIMD(ctx context.Context, docURL string) (*oauthCIMDMetadata, error) {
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
	var meta oauthCIMDMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return nil, oauthErrf(400, "invalid_client_metadata", "client metadata document is not valid JSON")
	}
	return &meta, nil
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
