package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/cluster"
	"github.com/meadow-platform/meadow/internal/db"
)

// SettingRetention is the instance data-retention policy (days per table).
const SettingRetention = "retention"

// RetentionConfig holds retention windows in days (0 = keep forever for that table).
type RetentionConfig struct {
	EventsDays            int `json:"events_days"`
	WebhookDeliveriesDays int `json:"webhook_deliveries_days"`
	AuditDays             int `json:"audit_days"`
}

func (s *Service) envRetention() RetentionConfig {
	d := s.Cfg.AuditRetentionDays
	if d <= 0 {
		d = 365
	}
	return RetentionConfig{EventsDays: 90, WebhookDeliveriesDays: 30, AuditDays: d}
}

func retentionFromMap(m map[string]any) RetentionConfig {
	b, _ := json.Marshal(m)
	var c RetentionConfig
	json.Unmarshal(b, &c)
	return c
}

// EffectiveRetention returns the retention policy used by the daily prune job.
func (s *Service) EffectiveRetention(ctx context.Context) (RetentionConfig, string, error) {
	def := s.envRetention()
	var cfg map[string]any
	err := s.DB.QueryRow(ctx, `select config from meadow.instance_settings where key = $1`, SettingRetention).Scan(&cfg)
	if noRows(err) {
		return def, "env", nil
	}
	if err != nil {
		return def, "", err
	}
	return retentionFromMap(cfg), "settings", nil
}

// GetRetentionSetting returns the retention policy for the admin API.
func (s *Service) GetRetentionSetting(ctx context.Context) (*SettingView, error) {
	def := s.envRetention()
	var cfg map[string]any
	var at time.Time
	var by string
	err := s.DB.QueryRow(ctx, `select i.config, i.updated_at, coalesce(u.name, '') from meadow.instance_settings i
		left join meadow.users u on u.id = i.updated_by where i.key = $1`, SettingRetention).Scan(&cfg, &at, &by)
	if noRows(err) {
		return &SettingView{Key: SettingRetention, Config: toMap(def), Secrets: map[string]SecretState{}, Source: "env"}, nil
	}
	if err != nil {
		return nil, err
	}
	eff, src, err := s.EffectiveRetention(ctx)
	if err != nil {
		return nil, err
	}
	t := at
	return &SettingView{Key: SettingRetention, Config: toMap(eff), Secrets: map[string]SecretState{}, Source: src, UpdatedAt: &t, UpdatedBy: by}, nil
}

// SaveRetentionSetting stores retention days and writes an audit event.
func (s *Service) SaveRetentionSetting(ctx context.Context, in SettingInput, userID string) (*SettingView, error) {
	next := retentionFromMap(in.Config)
	if next.EventsDays < 0 || next.WebhookDeliveriesDays < 0 || next.AuditDays < 0 {
		return nil, errf(400, "retention days must be zero or positive")
	}
	old, _, _ := s.EffectiveRetention(ctx)
	if _, err := s.DB.Exec(ctx, `insert into meadow.instance_settings(key, config, updated_by, updated_at) values ($1,$2,$3,now())
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`,
		SettingRetention, toMap(next), nullable(userID)); err != nil {
		return nil, err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanSettings, SettingRetention)
	s.Audit(ctx, "", userID, "", "settings.retention.update", SettingRetention, map[string]any{"old": old, "new": next})
	return s.GetRetentionSetting(ctx)
}

// ResetRetentionSetting removes stored retention (environment defaults apply).
func (s *Service) ResetRetentionSetting(ctx context.Context, userID string) (*SettingView, error) {
	if _, err := s.DB.Exec(ctx, `delete from meadow.instance_settings where key = $1`, SettingRetention); err != nil {
		return nil, err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanSettings, SettingRetention)
	s.Audit(ctx, "", userID, "", "settings.reset", SettingRetention, nil)
	return s.GetRetentionSetting(ctx)
}

const retentionBatch = 5000

// RetentionJob prunes old events, webhook deliveries, audit tables under a cluster lock.
func (s *Service) RetentionJob(ctx context.Context) error {
	return db.WithLock(ctx, s.DB, db.LockAuditPrune, func(*pgxpool.Conn) error {
		cfg, _, err := s.EffectiveRetention(ctx)
		if err != nil {
			return err
		}
		var total int64
		if cfg.EventsDays > 0 {
			n, err := s.batchDelete(ctx, `delete from meadow.events where ctid in (
				select ctid from meadow.events where created_at < now() - ($1::int * interval '1 day') limit $2)`, cfg.EventsDays)
			if err != nil {
				return err
			}
			total += n
		}
		if cfg.WebhookDeliveriesDays > 0 {
			n, err := s.batchDelete(ctx, `delete from meadow.webhook_deliveries where ctid in (
				select ctid from meadow.webhook_deliveries where at < now() - ($1::int * interval '1 day') limit $2)`, cfg.WebhookDeliveriesDays)
			if err != nil {
				return err
			}
			total += n
		}
		if cfg.AuditDays > 0 {
			n, err := s.batchDelete(ctx, `delete from meadow.audit_log where ctid in (
				select ctid from meadow.audit_log where at < now() - ($1::int * interval '1 day') limit $2)`, cfg.AuditDays)
			if err != nil {
				return err
			}
			total += n
			n2, err := s.PruneAuditEvents(ctx, cfg.AuditDays)
			if err != nil {
				return err
			}
			total += n2
		}
		if total > 0 {
			slogInfoRetention(ctx, total, cfg)
		}
		return nil
	})
}

func (s *Service) batchDelete(ctx context.Context, sql string, days int) (int64, error) {
	var n int64
	for {
		tag, err := s.DB.Exec(ctx, sql, days, retentionBatch)
		if err != nil {
			return n, err
		}
		if tag.RowsAffected() == 0 {
			return n, nil
		}
		n += tag.RowsAffected()
		if tag.RowsAffected() < retentionBatch {
			return n, nil
		}
	}
}
