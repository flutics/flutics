// Package cpintegrations calls the control plane's connections broker.
package cpintegrations

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cell"
	"github.com/google/uuid"
)

// Permissions the broker checks, one per kind of call.
const (
	PermManage = "integrations:manage"
	PermSource = "integrations:source"
	PermStatus = "integrations:status"
	PermSend   = "integrations:send"
)

// Client signs each request with the cell's assertion key.
type Client struct {
	Origin   string // control-plane origin serving /integrations
	Audience string // control-plane issuer
	CellID   string // also the key id
	Key      ed25519.PrivateKey
	HTTP     *http.Client
}

// Caller is the org and user a request is made for.
type Caller struct {
	OrgSlug, OrgID, UserID, Email, Issuer string
}

// Error is a refusal by the broker.
type Error struct {
	Status int
	Code   string
	// ProviderCode is the provider's own status for provider_rejected.
	ProviderCode int
}

func (e *Error) Error() string {
	return fmt.Sprintf("control plane integrations: HTTP %d %s", e.Status, e.Code)
}

// Do calls /integrations/{provider}/{route}. in is sent as JSON when not nil and
// out is decoded from a 2xx answer when not nil.
func (c *Client) Do(ctx context.Context, who Caller, perm, method, provider, route string, in, out any) error {
	if c.Origin == "" || c.Audience == "" || c.CellID == "" || len(c.Key) != ed25519.PrivateKeySize {
		return errors.New("control plane integrations are not configured on this cell")
	}
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	sum := sha256.Sum256(body)
	tok, err := cell.SignOrgUserAssertion(c.CellID, c.Key, cell.OrgUserAssertionClaims{
		Iss: who.Issuer, Aud: strings.TrimRight(c.Audience, "/"), Sub: who.UserID, Email: who.Email,
		Org: who.OrgSlug, OrgID: who.OrgID, CellID: c.CellID, Perms: []string{perm},
		Jti: uuid.NewString(), BodySHA256: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return err
	}
	target := strings.TrimRight(c.Origin, "/") + "/integrations/" + url.PathEscape(provider) + "/" + url.PathEscape(route)
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		// A redirect would drop the body the assertion is bound to.
		hc = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("control plane integrations: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("control plane integrations: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error        string `json:"error"`
			ProviderCode int    `json:"provider_code"`
		}
		_ = json.Unmarshal(raw, &e) // an unreadable error body still carries the status
		return &Error{Status: resp.StatusCode, Code: e.Error, ProviderCode: e.ProviderCode}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return errors.New("control plane integrations: unreadable response")
	}
	return nil
}
