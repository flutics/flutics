package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/flutics/meadow/internal/ratelimit"
)

// settingsFingerprint changes whenever a stored instance setting changes.
func (s *Service) settingsFingerprint(ctx context.Context) (string, error) {
	var fp string
	err := s.DB.QueryRow(ctx, `select count(*)::text || '/' || coalesce(max(updated_at)::text, '') from meadow.instance_settings`).Scan(&fp)
	return fp, err
}

// OnSettingsChanged re-applies settings after a NOTIFY from another instance
// (key "" means "re-read everything", e.g. after the listener reconnected).
func (s *Service) OnSettingsChanged(ctx context.Context, key string, log *slog.Logger) {
	if key != "" && key != SettingStorage {
		return
	}
	if err := s.ApplySettings(ctx, SettingStorage); err != nil {
		log.Error("reload storage settings", "err", err)
		return
	}
	log.Info("storage settings reloaded", "backend", s.Store.Describe())
}

// PollSettings is the fallback for missed notifications: it re-applies
// settings when the stored rows change.
func (s *Service) PollSettings(ctx context.Context, every time.Duration, log *slog.Logger) {
	last, _ := s.settingsFingerprint(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fp, err := s.settingsFingerprint(ctx)
			if err != nil || fp == last {
				continue
			}
			last = fp
			s.OnSettingsChanged(ctx, "", log)
		}
	}
}

// Cleanup removes expired rows from shared tables. It runs as a cluster job
// (one instance per run).
func (s *Service) Cleanup(ctx context.Context) error {
	for _, q := range []string{
		`delete from meadow.sessions where expires_at < now() - interval '1 day'`,
		`delete from meadow.event_outbox where processed_at < now() - interval '7 days'`,
		`delete from meadow.instances where last_seen < now() - interval '1 hour'`,
		`delete from meadow.usage_hourly where hour < now() - interval '35 days'`,
		`delete from meadow.app_uploads where expires_at < now() - interval '1 day'`,
	} {
		if _, err := s.DB.Exec(ctx, q); err != nil {
			return err
		}
	}
	if c, ok := s.Limiter.Backend.(ratelimit.Cleaner); ok {
		if _, err := c.Cleanup(ctx); err != nil {
			return err
		}
	}
	return nil
}
