package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
)

// effectiveQueryLimits applies workspace and manifest limits capped by instance configuration.
func (s *Service) effectiveQueryLimits(ctx context.Context, wsID string, l *manifest.Limits) (maxRows int, maxBytes int, timeout time.Duration) {
	maxRows = s.Cfg.DefaultMaxRows
	timeout = s.Cfg.DefaultQueryTimeout
	maxBytes = s.Cfg.MaxResultBytes
	if wsID != "" {
		if wl, err := s.loadWorkspaceQueryLimits(ctx, wsID); err == nil && wl != nil {
			applyLimits(wl, &maxRows, &maxBytes, &timeout)
		}
	}
	if l != nil {
		applyLimits(l, &maxRows, &maxBytes, &timeout)
	}
	if maxRows > s.Cfg.MaxRows {
		maxRows = s.Cfg.MaxRows
	}
	if maxBytes > s.Cfg.MaxResultBytes {
		maxBytes = s.Cfg.MaxResultBytes
	}
	if timeout > s.Cfg.MaxQueryTimeout {
		timeout = s.Cfg.MaxQueryTimeout
	}
	if maxRows <= 0 {
		maxRows = 5000
	}
	if maxBytes <= 0 {
		maxBytes = s.Cfg.MaxResultBytes
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return maxRows, maxBytes, timeout
}

func applyLimits(l *manifest.Limits, maxRows *int, maxBytes *int, timeout *time.Duration) {
	if l.MaxRows > 0 {
		*maxRows = l.MaxRows
	}
	if l.MaxBytes > 0 {
		*maxBytes = l.MaxBytes
	}
	if l.Timeout != "" {
		if d, err := time.ParseDuration(l.Timeout); err == nil && d > 0 {
			*timeout = d
		}
	}
}

// GetWorkspaceQueryLimits returns stored per-workspace caps (nil when unset).
func (s *Service) GetWorkspaceQueryLimits(ctx context.Context, wsID string) (*manifest.Limits, error) {
	return s.loadWorkspaceQueryLimits(ctx, wsID)
}

func (s *Service) loadWorkspaceQueryLimits(ctx context.Context, wsID string) (*manifest.Limits, error) {
	var raw []byte
	if err := s.DB.QueryRow(ctx, `select query_limits from meadow.workspaces where id = $1`, wsID).Scan(&raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "{}" {
		return nil, nil
	}
	var lim manifest.Limits
	if err := json.Unmarshal(raw, &lim); err != nil {
		return nil, err
	}
	return &lim, nil
}

// SetWorkspaceQueryLimits stores per-workspace query caps (instance/workspace admins).
func (s *Service) SetWorkspaceQueryLimits(ctx context.Context, wsID string, lim manifest.Limits) error {
	b, err := json.Marshal(lim)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `update meadow.workspaces set query_limits = $2 where id = $1`, wsID, b)
	return err
}

// effectiveActionLimits applies manifest action limits capped by instance configuration.
func (s *Service) effectiveActionLimits(ctx context.Context, wsID string, l *manifest.ActionLimits, transaction bool) time.Duration {
	timeout := s.Cfg.DefaultActionTimeout
	if transaction {
		timeout = s.Cfg.DefaultTransactionTimeout
	}
	if wsID != "" {
		if wl, err := s.loadWorkspaceQueryLimits(ctx, wsID); err == nil && wl != nil && wl.Timeout != "" {
			if d, err := time.ParseDuration(wl.Timeout); err == nil && d > 0 {
				timeout = d
			}
		}
	}
	if l != nil && l.Timeout != "" {
		if d, err := time.ParseDuration(l.Timeout); err == nil && d > 0 {
			timeout = d
		}
	}
	if timeout > s.Cfg.MaxActionTimeout {
		timeout = s.Cfg.MaxActionTimeout
	}
	if timeout <= 0 {
		if transaction {
			timeout = 15 * time.Second
		} else {
			timeout = 5 * time.Second
		}
	}
	return timeout
}
