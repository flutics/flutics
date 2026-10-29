package core

import (
	"context"
	"log/slog"
)

func slogInfoRetention(ctx context.Context, deleted int64, cfg RetentionConfig) {
	slog.InfoContext(ctx, "data retention prune", "deleted", deleted, "events_days", cfg.EventsDays,
		"webhook_deliveries_days", cfg.WebhookDeliveriesDays, "audit_days", cfg.AuditDays, "email_days", cfg.EmailDays)
}
