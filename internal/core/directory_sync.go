package core

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// DirectorySyncConfig is workspace Google Workspace directory sync (write-only credentials).
type DirectorySyncConfig struct {
	Provider         string          `json:"provider"`
	Customer         string          `json:"customer"`
	AdminEmail       string          `json:"admin_email"`
	Credentials      string          `json:"credentials,omitempty"`
	HasCredentials   bool            `json:"has_credentials"`
	Enabled          bool            `json:"enabled"`
	SyncEverySeconds int             `json:"sync_every_seconds"`
	LastRunAt        *time.Time      `json:"last_run_at,omitempty"`
	LastError        string          `json:"last_error,omitempty"`
	LastStats        json.RawMessage `json:"last_stats,omitempty"`
}

const defaultDirectorySyncEvery = 1800

func (s *Service) GetDirectorySync(ctx context.Context, wsID string, withCreds bool) (*DirectorySyncConfig, error) {
	c := &DirectorySyncConfig{Provider: "google", SyncEverySeconds: defaultDirectorySyncEvery}
	var enc []byte
	err := s.DB.QueryRow(ctx, `select customer, admin_email, credentials_enc, enabled, sync_every_seconds, last_run_at, last_error, last_stats
		from flutics.directory_syncs where workspace_id = $1`, wsID).
		Scan(&c.Customer, &c.AdminEmail, &enc, &c.Enabled, &c.SyncEverySeconds, &c.LastRunAt, &c.LastError, &c.LastStats)
	if noRows(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	c.HasCredentials = len(enc) > 0
	if withCreds && len(enc) > 0 {
		p, err := s.openOrgEnc(ctx, enc)
		if err != nil {
			return nil, err
		}
		c.Credentials = string(p)
	}
	return c, nil
}

func (s *Service) PutDirectorySync(ctx context.Context, wsID string, c *DirectorySyncConfig) error {
	if c.SyncEverySeconds <= 0 {
		c.SyncEverySeconds = defaultDirectorySyncEvery
	}
	if c.SyncEverySeconds < 300 {
		return errf(400, "sync interval must be at least 300 seconds")
	}
	var enc []byte
	if c.Credentials != "" {
		var err error
		if enc, err = s.sealOrgEnc(ctx, []byte(c.Credentials)); err != nil {
			return err
		}
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.directory_syncs(workspace_id, provider, customer, admin_email, credentials_enc, enabled, sync_every_seconds, org_id)
		values ($1,'google',$2,$3,$4,$5,$6,(select w.org_id from flutics.workspaces w where w.id = $1))
		on conflict (workspace_id) do update set customer = excluded.customer, admin_email = excluded.admin_email,
		  credentials_enc = coalesce(excluded.credentials_enc, flutics.directory_syncs.credentials_enc),
		  enabled = excluded.enabled, sync_every_seconds = excluded.sync_every_seconds, updated_at = now()`,
		wsID, strings.TrimSpace(c.Customer), strings.TrimSpace(c.AdminEmail), enc, c.Enabled, c.SyncEverySeconds)
	return err
}

func (s *Service) recordDirectorySyncRun(ctx context.Context, wsID string, stats map[string]any, runErr error) {
	statsJSON, _ := json.Marshal(stats)
	errMsg := sanitizeDirectorySyncError(runErr)
	s.DB.Exec(ctx, `update flutics.directory_syncs set last_run_at = now(), last_error = $2, last_stats = $3, updated_at = now() where workspace_id = $1`,
		wsID, errMsg, statsJSON)
}

var directorySyncErrBody = regexp.MustCompile(`(?i)(\[|\{).*(?:\}|\])`)

func sanitizeDirectorySyncError(runErr error) string {
	if runErr == nil {
		return ""
	}
	msg := runErr.Error()
	if loc := strings.Index(msg, "google directory API"); loc >= 0 {
		msg = msg[:loc+len("google directory API")] + " error"
	}
	msg = directorySyncErrBody.ReplaceAllString(msg, "")
	msg = strings.TrimSpace(msg)
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}
