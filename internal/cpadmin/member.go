// Package cpadmin calls the Flutics cloud control-plane admin API from a cell.
package cpadmin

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

// InviteMember asks the control plane to create or link a login identity and issue an enrollment link.
func InviteMember(ctx context.Context, adminOrigin, adminToken, orgSlug, email string) (enrollmentURL string, status int, err error) {
	origin := strings.TrimRight(strings.TrimSpace(adminOrigin), "/")
	if origin == "" || strings.TrimSpace(adminToken) == "" {
		return "", 0, fmt.Errorf("control plane admin API is not configured")
	}
	body, _ := json.Marshal(map[string]string{"email": strings.TrimSpace(email), "role": "member"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/admin/v1/orgs/"+orgSlug+"/members", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(adminToken))
	hc := &http.Client{Timeout: 30 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var out struct {
			EnrollmentURL string `json:"enrollment_url"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return "", resp.StatusCode, err
		}
		return strings.TrimSpace(out.EnrollmentURL), resp.StatusCode, nil
	}
	var api struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &api)
	msg := strings.TrimSpace(api.Error)
	if msg == "" {
		msg = strings.TrimSpace(string(b))
	}
	if msg == "" {
		msg = "control plane request failed"
	}
	return "", resp.StatusCode, fmt.Errorf("%s", msg)
}
