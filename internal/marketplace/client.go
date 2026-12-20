package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	maxJSONBody   = 2 << 20
	maxBundleJSON = 8 << 20 // 5 MiB bundle as base64 (~6.7 MiB) + JSON overhead
)

// ListingCard is one row from GET /marketplace/v1/listings.
type ListingCard struct {
	Publisher     string `json:"publisher"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Kind          string `json:"kind,omitempty"` // app | bundle
	Summary       string `json:"summary"`
	Category      string `json:"category"`
	Official      bool   `json:"official"`
	PublisherName string `json:"publisher_name"`
	LatestVersion string `json:"latest_version"`
	// Set on bundle cards only.
	Apps []BundleMember `json:"apps,omitempty"`
	// Set by the cell API on listings.
	Installed       bool `json:"installed,omitempty"`
	UpdateAvailable bool `json:"update_available,omitempty"`
	// Bundle cards only: member apps behind the listing pin count.
	UpdateCount int `json:"update_count,omitempty"`
}

// BundleMember is one app pinned in a bundle listing (catalog metadata).
type BundleMember struct {
	Publisher   string          `json:"publisher"`
	Slug        string          `json:"slug"`
	Version     string          `json:"version"`
	Name        string          `json:"name,omitempty"`
	SHA256      string          `json:"sha256,omitempty"`
	DownloadURL string          `json:"download_url,omitempty"`
	Permissions json.RawMessage `json:"permissions,omitempty"`
}

type ListingsResult struct {
	Listings   []ListingCard `json:"listings"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

type VersionMeta struct {
	Version     string          `json:"version"`
	SHA256      string          `json:"sha256"`
	Signature   string          `json:"signature"`
	Kid         string          `json:"kid"`
	Permissions json.RawMessage `json:"permissions"`
	Apps        []BundleMember  `json:"apps,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
}

type ListingDetail struct {
	Slug        string   `json:"slug"`
	Kind        string   `json:"kind,omitempty"`
	Name        string   `json:"name"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	Screenshots []string `json:"screenshots"`
	PriceCents  *int     `json:"price_cents"`
	Publisher   struct {
		Slug         string `json:"slug"`
		DisplayName  string `json:"display_name"`
		Official     bool   `json:"official"`
		Bio          string `json:"bio,omitempty"`
		WebsiteURL   string `json:"website_url,omitempty"`
		SupportEmail string `json:"support_email,omitempty"`
	} `json:"publisher"`
	Apps     []BundleMember `json:"apps,omitempty"`
	Versions []VersionMeta  `json:"versions"`
}

// Client reads the public marketplace catalog (no auth).
type Client struct {
	base string
	http *http.Client
	Keys *KeySet
}

// NewClient builds a catalog client for baseURL (FLUTICS_MARKETPLACE_URL).
func NewClient(baseURL string) (*Client, error) {
	u, err := parseHTTPSBase(baseURL)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	c := &Client{base: u, http: hc}
	c.Keys = NewKeySet(u, hc)
	return c, nil
}

func parseHTTPSBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "https://login.flutics.com"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid marketplace URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return "", errors.New("marketplace URL must be https (http only for localhost)")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func isLoopback(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func (c *Client) ListListings(ctx context.Context, q url.Values) (ListingsResult, error) {
	path := c.base + "/marketplace/v1/listings"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out ListingsResult
	if err := c.getJSON(ctx, path, maxJSONBody, &out); err != nil {
		return out, err
	}
	return out, nil
}

// safeSegment rejects "." and ".." and anything outside a plain slug/version charset so a
// caller cannot steer requests outside /marketplace/v1/listings/.
var safeSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func checkSegments(parts ...string) error {
	for _, p := range parts {
		if !safeSegment.MatchString(p) || strings.Contains(p, "..") {
			return errors.New("invalid publisher, slug or version")
		}
	}
	return nil
}

func (c *Client) GetListing(ctx context.Context, publisher, slug string) (ListingDetail, error) {
	if err := checkSegments(publisher, slug); err != nil {
		return ListingDetail{}, err
	}
	path := fmt.Sprintf("%s/marketplace/v1/listings/%s/%s",
		c.base, url.PathEscape(publisher), url.PathEscape(slug))
	var out ListingDetail
	if err := c.getJSON(ctx, path, maxJSONBody, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (c *Client) DownloadBundle(ctx context.Context, publisher, slug, version string) (Bundle, error) {
	if err := checkSegments(publisher, slug, version); err != nil {
		return Bundle{}, err
	}
	path := fmt.Sprintf("%s/marketplace/v1/listings/%s/%s/versions/%s/bundle",
		c.base, url.PathEscape(publisher), url.PathEscape(slug), url.PathEscape(version))
	var wire struct {
		Manifest  string `json:"manifest"`
		BundleB64 string `json:"bundle_b64"`
		SHA256    string `json:"sha256"`
		Signature string `json:"signature"`
		Kid       string `json:"kid"`
	}
	if err := c.getJSON(ctx, path, maxBundleJSON, &wire); err != nil {
		return Bundle{}, err
	}
	bun, err := DecodeBundleB64(wire.BundleB64)
	if err != nil {
		return Bundle{}, err
	}
	if len(bun) > 5<<20 {
		return Bundle{}, errors.New("bundle too large")
	}
	return Bundle{
		Manifest:  []byte(wire.Manifest),
		Bundle:    bun,
		SHA256:    wire.SHA256,
		Signature: wire.Signature,
		Kid:       wire.Kid,
	}, nil
}

func (c *Client) getJSON(ctx context.Context, url string, limit int64, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return errors.New("marketplace response too large")
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("marketplace HTTP %d", res.StatusCode)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("marketplace response: %w", err)
	}
	return nil
}
