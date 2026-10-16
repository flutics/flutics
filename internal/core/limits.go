package core

import (
	"time"

	"github.com/flutics/meadow/internal/manifest"
)

// effectiveQueryLimits applies manifest limits capped by instance configuration.
func (s *Service) effectiveQueryLimits(l *manifest.Limits) (maxRows int, maxBytes int, timeout time.Duration) {
	maxRows = s.Cfg.DefaultMaxRows
	timeout = s.Cfg.DefaultQueryTimeout
	maxBytes = s.Cfg.MaxResultBytes
	if l != nil {
		if l.MaxRows > 0 {
			maxRows = l.MaxRows
		}
		if l.MaxBytes > 0 {
			maxBytes = l.MaxBytes
		}
		if l.Timeout != "" {
			if d, err := time.ParseDuration(l.Timeout); err == nil && d > 0 {
				timeout = d
			}
		}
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
		maxRows = 1000
	}
	if maxBytes <= 0 {
		maxBytes = s.Cfg.MaxResultBytes
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return maxRows, maxBytes, timeout
}

// effectiveActionLimits applies manifest action limits capped by instance configuration.
func (s *Service) effectiveActionLimits(l *manifest.ActionLimits, transaction bool) time.Duration {
	timeout := s.Cfg.DefaultActionTimeout
	if transaction {
		timeout = s.Cfg.DefaultTransactionTimeout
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
