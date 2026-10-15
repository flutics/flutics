package core

import (
	"time"

	"github.com/flutics/meadow/internal/manifest"
)

// effectiveQueryLimits applies manifest limits capped by instance configuration.
func (s *Service) effectiveQueryLimits(l *manifest.Limits) (maxRows int, timeout time.Duration) {
	maxRows = s.Cfg.DefaultMaxRows
	timeout = s.Cfg.DefaultQueryTimeout
	if l != nil {
		if l.MaxRows > 0 {
			maxRows = l.MaxRows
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
	if timeout > s.Cfg.MaxQueryTimeout {
		timeout = s.Cfg.MaxQueryTimeout
	}
	if maxRows <= 0 {
		maxRows = 1000
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return maxRows, timeout
}
