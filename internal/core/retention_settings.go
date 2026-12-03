package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	retentionMaxDays      = 3650
	retentionAuditMinDays = 30
)

// SettingRetention is the instance data-retention policy (days per table).
const SettingRetention = "retention"

// RetentionConfig holds retention windows in days (0 = keep forever for that table).
type RetentionConfig struct {
	EventsDays            int `json:"events_days"`
	WebhookDeliveriesDays int `json:"webhook_deliveries_days"`
	AuditDays             int `json:"audit_days"`
	EmailDays             int `json:"email_days"`
}

func (s *Service) envRetention() RetentionConfig {
	d := s.Cfg.AuditRetentionDays
	if d <= 0 {
		d = 365
	}
	return RetentionConfig{EventsDays: 90, WebhookDeliveriesDays: 30, AuditDays: d, EmailDays: 90}
}

func retentionInt(v any) (int, error) {
	switch x := v.(type) {
	case json.Number:
		i, err := x.Int64()
		if err != nil {
			return 0, fmt.Errorf("not an integer")
		}
		if i < math.MinInt32 || i > math.MaxInt32 {
			return 0, fmt.Errorf("out of range")
		}
		return int(i), nil
	case float64:
		if x != math.Trunc(x) {
			return 0, fmt.Errorf("not an integer")
		}
		if x < math.MinInt32 || x > math.MaxInt32 {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	case int:
		return x, nil
	case int64:
		if x < math.MinInt32 || x > math.MaxInt32 {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	default:
		return 0, fmt.Errorf("not an integer")
	}
}

func applyRetentionPatch(cur RetentionConfig, m map[string]any) (RetentionConfig, error) {
	if m == nil {
		return cur, nil
	}
	next := cur
	if v, ok := m["events_days"]; ok {
		n, err := retentionInt(v)
		if err != nil {
			return RetentionConfig{}, errf(400, "events_days must be an integer")
		}
		next.EventsDays = n
	}
	if v, ok := m["webhook_deliveries_days"]; ok {
		n, err := retentionInt(v)
		if err != nil {
			return RetentionConfig{}, errf(400, "webhook_deliveries_days must be an integer")
		}
		next.WebhookDeliveriesDays = n
	}
	if v, ok := m["audit_days"]; ok {
		n, err := retentionInt(v)
		if err != nil {
			return RetentionConfig{}, errf(400, "audit_days must be an integer")
		}
		next.AuditDays = n
	}
	if v, ok := m["email_days"]; ok {
		n, err := retentionInt(v)
		if err != nil {
			return RetentionConfig{}, errf(400, "email_days must be an integer")
		}
		next.EmailDays = n
	}
	return next, nil
}

func validateRetentionConfig(c RetentionConfig) error {
	if err := validateRetentionDays("events_days", c.EventsDays, true); err != nil {
		return err
	}
	if err := validateRetentionDays("webhook_deliveries_days", c.WebhookDeliveriesDays, true); err != nil {
		return err
	}
	if err := validateAuditRetentionDays(c.AuditDays); err != nil {
		return err
	}
	if err := validateRetentionDays("email_days", c.EmailDays, true); err != nil {
		return err
	}
	return nil
}

func validateRetentionDays(field string, days int, allowZero bool) error {
	if days == 0 && allowZero {
		return nil
	}
	if days < 1 || days > retentionMaxDays {
		return errf(400, "%s must be 0 (keep forever) or between 1 and %d days", field, retentionMaxDays)
	}
	return nil
}

func validateAuditRetentionDays(days int) error {
	if days == 0 {
		return nil
	}
	if days < retentionAuditMinDays || days > retentionMaxDays {
		return errf(400, "audit_days must be 0 (keep forever) or between %d and %d days", retentionAuditMinDays, retentionMaxDays)
	}
	return nil
}

// EffectiveRetention returns the retention policy used by the daily prune job.
func (s *Service) EffectiveRetention(ctx context.Context) (RetentionConfig, string, error) {
	def := s.envRetention()
	var cfg map[string]any
	err := s.DB.QueryRow(ctx, `select config from flutics.instance_settings where key = $1`, SettingRetention).Scan(&cfg)
	if noRows(err) {
		return def, "env", nil
	}
	if err != nil {
		return def, "", err
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return def, "", err
	}
	var stored RetentionConfig
	if err := json.Unmarshal(b, &stored); err != nil {
		return def, "", err
	}
	return stored, "settings", nil
}

// GetRetentionSetting returns the retention policy for the admin API.
func (s *Service) GetRetentionSetting(ctx context.Context) (*SettingView, error) {
	def := s.envRetention()
	var cfg map[string]any
	var at time.Time
	var by string
	err := s.DB.QueryRow(ctx, `select i.config, i.updated_at, coalesce(u.name, '') from flutics.instance_settings i
		left join flutics.users u on u.id = i.updated_by where i.key = $1`, SettingRetention).Scan(&cfg, &at, &by)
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
	cur, _, err := s.EffectiveRetention(ctx)
	if err != nil {
		return nil, err
	}
	next, err := applyRetentionPatch(cur, in.Config)
	if err != nil {
		return nil, err
	}
	if err := validateRetentionConfig(next); err != nil {
		return nil, err
	}
	old := cur
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_by, updated_at, org_id) values ($1,$2,$3,now(),$4)
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`,
		SettingRetention, toMap(next), nullable(userID), oid); err != nil {
		return nil, err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanSettings, SettingRetention)
	s.Audit(ctx, "", userID, "", "settings.retention.update", SettingRetention, map[string]any{"old": old, "new": next})
	return s.GetRetentionSetting(ctx)
}

// ResetRetentionSetting removes stored retention (environment defaults apply).
func (s *Service) ResetRetentionSetting(ctx context.Context, userID string) (*SettingView, error) {
	if _, err := s.DB.Exec(ctx, `delete from flutics.instance_settings where key = $1`, SettingRetention); err != nil {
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
		var pruneErrs []error
		if cfg.EventsDays > 0 {
			n, err := s.batchDelete(ctx, `delete from flutics.events where ctid in (
				select ctid from flutics.events where created_at < now() - ($1::int * interval '1 day') limit $2)`, cfg.EventsDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune events failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("events: %w", err))
			} else {
				total += n
			}
		}
		if cfg.EventsDays > 0 {
			n, err := s.pruneAppEvents(ctx, cfg.EventsDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune app_events failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("app_events: %w", err))
			}
			total += n
		}
		if cfg.WebhookDeliveriesDays > 0 {
			n, err := s.batchDelete(ctx, `delete from flutics.webhook_deliveries where ctid in (
				select ctid from flutics.webhook_deliveries where at < now() - ($1::int * interval '1 day') limit $2)`, cfg.WebhookDeliveriesDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune webhook_deliveries failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("webhook_deliveries: %w", err))
			} else {
				total += n
			}
		}
		if cfg.AuditDays > 0 {
			n, err := s.batchDelete(ctx, `delete from flutics.audit_log where ctid in (
				select ctid from flutics.audit_log where at < now() - ($1::int * interval '1 day') limit $2)`, cfg.AuditDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune audit_log failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("audit_log: %w", err))
			} else {
				total += n
			}
			n2, err := s.batchDelete(ctx, `delete from flutics.audit_events where ctid in (
				select ctid from flutics.audit_events where ts < now() - ($1::int * interval '1 day') limit $2)`, cfg.AuditDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune audit_events failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("audit_events: %w", err))
			} else {
				total += n2
			}
		}
		if cfg.EmailDays > 0 {
			n, err := s.batchDelete(ctx, `delete from flutics.email_outbox where ctid in (
				select ctid from flutics.email_outbox where created_at < now() - ($1::int * interval '1 day') limit $2)`, cfg.EmailDays)
			if err != nil {
				slog.ErrorContext(ctx, "retention prune email_outbox failed", "err", err)
				pruneErrs = append(pruneErrs, fmt.Errorf("email_outbox: %w", err))
			} else {
				total += n
			}
		}
		if total > 0 {
			slogInfoRetention(ctx, total, cfg)
		}
		return errors.Join(pruneErrs...)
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
