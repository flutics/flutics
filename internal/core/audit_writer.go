package core

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

const (
	auditBatchMax   = 128
	auditFlushEvery = 100 * time.Millisecond
	auditQueueCap   = 8192
)

// auditEventRow is one queued audit insert.
type auditEventRow struct {
	OrgID       string
	WorkspaceID *string
	ActorID     *string
	ActorKind   string
	IP          string
	UserAgent   string
	Action      string
	TargetType  string
	TargetID    string
	AppSlug     string
	RequestID   string
	Outcome     string
	HTTPStatus  int
	Details     map[string]any
}

// StartAuditWriter drains the audit queue with batched inserts. Call once at startup.
func (s *Service) StartAuditWriter(ctx context.Context) {
	if s.auditCh != nil {
		return
	}
	s.auditCh = make(chan auditEventRow, auditQueueCap)
	go s.auditWriterLoop(ctx)
}

func (s *Service) auditWriterLoop(ctx context.Context) {
	tick := time.NewTicker(auditFlushEvery)
	defer tick.Stop()
	buf := make([]auditEventRow, 0, auditBatchMax)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		if err := s.insertAuditBatch(context.WithoutCancel(ctx), buf); err != nil {
			slog.ErrorContext(ctx, "audit batch write failed", "n", len(buf), "err", err)
			for _, row := range buf {
				if err := s.insertAuditOne(context.WithoutCancel(ctx), row); err != nil {
					slog.ErrorContext(ctx, "audit sync fallback failed", "action", row.Action, "err", err)
				}
			}
		}
		buf = buf[:0]
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case row := <-s.auditCh:
			buf = append(buf, row)
			if len(buf) >= auditBatchMax {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (s *Service) enqueueAudit(row auditEventRow) {
	if s.auditCh == nil {
		if err := s.insertAuditOne(context.Background(), row); err != nil {
			slog.Error("audit write failed", "action", row.Action, "err", err)
		}
		return
	}
	select {
	case s.auditCh <- row:
	default:
		// ponytail: channel full → synchronous write; never drop security events.
		if err := s.insertAuditOne(context.Background(), row); err != nil {
			slog.Error("audit sync fallback failed", "action", row.Action, "err", err)
		}
	}
}

func (s *Service) insertAuditBatch(ctx context.Context, rows []auditEventRow) error {
	for _, r := range rows {
		if err := s.insertAuditOne(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) insertAuditOne(ctx context.Context, r auditEventRow) error {
	writeCtx := s.auditWriteCtx(ctx, r)
	_, err := s.DB.Exec(writeCtx, `insert into flutics.audit_events(
		org_id, workspace_id, actor_id, actor_kind, ip, user_agent, action,
		target_type, target_id, app_slug, request_id, outcome, http_status, details)
		values (coalesce($1::uuid, (select w.org_id from flutics.workspaces w where w.id = $2::uuid)),$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		r.orgIDArg(), r.WorkspaceID, r.ActorID, r.ActorKind, nullIfEmpty(r.IP), nullIfEmpty(r.UserAgent),
		r.Action, r.TargetType, r.TargetID, nullIfEmpty(r.AppSlug), nullIfEmpty(r.RequestID),
		r.Outcome, nullHTTP(r.HTTPStatus), detailsJSON(r.Details))
	return err
}

func (r auditEventRow) orgIDArg() any {
	if r.OrgID == "" {
		return nil
	}
	id, err := uuid.Parse(r.OrgID)
	if err != nil {
		return nil
	}
	return id
}

func (s *Service) auditWriteCtx(ctx context.Context, r auditEventRow) context.Context {
	if r.OrgID != "" {
		if oid, err := org.ParseID(r.OrgID); err == nil {
			return org.WithContext(ctx, oid)
		}
	}
	if r.WorkspaceID != nil && *r.WorkspaceID != "" {
		var id string
		if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, *r.WorkspaceID).Scan(&id); err == nil && id != "" {
			if oid, err := org.ParseID(id); err == nil {
				return org.WithContext(ctx, oid)
			}
		}
	}
	return ctx
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullHTTP(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func detailsJSON(m map[string]any) []byte {
	if m == nil {
		return []byte("{}")
	}
	b, _ := json.Marshal(m)
	return b
}

// PruneAuditEvents deletes rows older than retentionDays (FLUTICS_AUDIT_RETENTION_DAYS).
func (s *Service) PruneAuditEvents(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = s.Cfg.AuditRetentionDays
	}
	if retentionDays <= 0 {
		retentionDays = 365
	}
	tag, err := s.DB.Exec(ctx, `delete from flutics.audit_events where ts < now() - ($1::int * interval '1 day')`, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func normalizeActorKind(ctx context.Context, actor, fallback string) string {
	if IsAgentCall(ctx) {
		return "mcp"
	}
	rm := RequestMetaFrom(ctx)
	switch rm.ActorKind {
	case "session", "pat":
		return "user"
	case "service":
		return "service"
	case "app":
		return "external"
	case "mcp":
		return "mcp"
	case "scim":
		return "service"
	case "anonymous":
		return "anonymous"
	}
	if actor == "hook" {
		return "hook"
	}
	if fallback != "" {
		return fallback
	}
	return "user"
}

func splitTarget(action, target string) (targetType, targetID, appSlug string) {
	targetID = target
	if target == "" {
		return "", "", ""
	}
	if i := strings.Index(target, "."); i > 0 {
		appSlug = target[:i]
		rest := target[i+1:]
		if j := strings.Index(rest, ":"); j > 0 {
			targetType = rest[:j]
			targetID = rest[j+1:]
		} else if strings.HasPrefix(action, "query.") || action == "query.run" {
			targetType = "query"
			targetID = rest
		} else if strings.HasPrefix(action, "action.") || action == "action.run" {
			targetType = "action"
			targetID = rest
		}
	}
	return targetType, targetID, appSlug
}
