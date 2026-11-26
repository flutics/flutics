// Package cpbilling proxies org billing reads/writes to the control plane org API.
package cpbilling

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Summary is customer-facing billing state (no payment provider).
type Summary struct {
	Plan    *Plan  `json:"plan"`
	Usage   Usage  `json:"usage"`
	Managed bool   `json:"managed"`
	CellID  string `json:"cell_id,omitempty"`
}

type Plan struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type Usage struct {
	WindowDays int     `json:"window_days"`
	Totals     []Meter `json:"totals"`
}

type Meter struct {
	Meter string  `json:"meter"`
	Value float64 `json:"value"`
}

// Client calls GET/PATCH /org/v1/orgs/{slug}/billing on the control plane.
type Client struct {
	Origin string
	HTTP   *http.Client
}

func (c *Client) origin() string {
	return strings.TrimRight(strings.TrimSpace(c.Origin), "/")
}

// Get loads billing summary; assertion is a compact JWS in Authorization Bearer.
func (c *Client) Get(ctx context.Context, orgSlug, assertion string) (*Summary, int, error) {
	return c.do(ctx, http.MethodGet, orgSlug, assertion, nil)
}

// Patch updates editable billing fields (plan name / notes); requires billing:manage in assertion.
func (c *Client) Patch(ctx context.Context, orgSlug, assertion string, body map[string]any) (*Summary, int, error) {
	return c.do(ctx, http.MethodPatch, orgSlug, assertion, body)
}

func (c *Client) do(ctx context.Context, method, orgSlug, assertion string, body map[string]any) (*Summary, int, error) {
	origin := c.origin()
	if origin == "" {
		return nil, 0, fmt.Errorf("control plane org API is not configured")
	}
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+"/org/v1/orgs/"+orgSlug+"/billing", rdr)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(assertion))
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out Summary
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, resp.StatusCode, err
		}
		return &out, resp.StatusCode, nil
	}
	var api struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &api)
	msg := strings.TrimSpace(api.Error)
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
	}
	if msg == "" {
		msg = "control plane request failed"
	}
	return nil, resp.StatusCode, fmt.Errorf("%s", msg)
}
