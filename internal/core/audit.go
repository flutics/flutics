package core

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"time"
)

type requestMetaKey struct{}

// RequestMeta is attached to HTTP (and derived) contexts for audit rows.
type RequestMeta struct {
	CorrelationID string
	IP            string
	UserAgent     string
	ActorKind     string // session | pat | app
	TokenID       string
	TokenName     string
}

// WithRequestMeta returns a child context carrying request metadata for audits.
func WithRequestMeta(ctx context.Context, m RequestMeta) context.Context {
	return context.WithValue(ctx, requestMetaKey{}, m)
}

// RequestMetaFrom reads request metadata from ctx (zero value when absent).
func RequestMetaFrom(ctx context.Context) RequestMeta {
	if v, ok := ctx.Value(requestMetaKey{}).(RequestMeta); ok {
		return v
	}
	return RequestMeta{}
}

// Audit appends a security-relevant row to meadow.audit_log. Failures are logged;
// callers are not blocked on persistence errors.
func (s *Service) Audit(ctx context.Context, wsID, actorID, actor, action, target string, meta map[string]any) {
	rm := RequestMetaFrom(ctx)
	var ws, aid any
	if wsID != "" {
		ws = wsID
	}
	if actorID != "" {
		aid = actorID
	}
	if meta == nil {
		meta = map[string]any{}
	}
	if rm.ActorKind != "" {
		meta["actor_kind"] = rm.ActorKind
	}
	if rm.TokenID != "" {
		meta["token_id"] = rm.TokenID
	}
	if rm.TokenName != "" {
		meta["token_name"] = rm.TokenName
	}
	if rm.UserAgent != "" {
		meta["user_agent"] = rm.UserAgent
	}
	var ip, corr any
	if rm.IP != "" {
		ip = rm.IP
	}
	if rm.CorrelationID != "" {
		corr = rm.CorrelationID
	}
	_, err := s.DB.Exec(ctx, `insert into meadow.audit_log(workspace_id, actor_id, actor, action, target, ip, correlation_id, meta)
		values ($1,$2,$3,$4,$5,$6,$7,$8)`, ws, aid, actor, action, target, ip, corr, meta)
	if err != nil {
		slog.ErrorContext(ctx, "audit log write failed", "action", action, "err", err)
	}
}

// AuditEntry is one row from meadow.audit_log.
type AuditEntry struct {
	ID            int64          `json:"id"`
	At            time.Time      `json:"at"`
	ActorID       *string        `json:"actor_id,omitempty"`
	Actor         string         `json:"actor"`
	Action        string         `json:"action"`
	Target        string         `json:"target"`
	IP            *string        `json:"ip,omitempty"`
	CorrelationID *string        `json:"correlation_id,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}

// AuditFilter lists workspace audit rows (newest first).
type AuditFilter struct {
	WorkspaceID string
	Action      string
	From        *time.Time
	To          *time.Time
	Limit       int
	Cursor      int64 // rows with id < Cursor
}

// ListAudit returns audit rows matching f and a next cursor (0 when done).
func (s *Service) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	q := `select l.id, l.at, l.actor_id::text, coalesce(nullif(l.actor,''), u.name, 'system'), l.action, l.target, l.ip, l.correlation_id, coalesce(l.meta,'{}'::jsonb)
		from meadow.audit_log l left join meadow.users u on u.id = l.actor_id where l.workspace_id = $1`
	args := []any{f.WorkspaceID}
	n := 2
	if f.Action != "" {
		q += ` and l.action = $` + itoa(n)
		args = append(args, f.Action)
		n++
	}
	if f.From != nil {
		q += ` and l.at >= $` + itoa(n)
		args = append(args, *f.From)
		n++
	}
	if f.To != nil {
		q += ` and l.at < $` + itoa(n)
		args = append(args, *f.To)
		n++
	}
	if f.Cursor > 0 {
		q += ` and l.id < $` + itoa(n)
		args = append(args, f.Cursor)
		n++
	}
	q += ` order by l.id desc limit $` + itoa(n)
	args = append(args, f.Limit+1)

	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var aid, ip, corr *string
		var meta []byte
		if err := rows.Scan(&e.ID, &e.At, &aid, &e.Actor, &e.Action, &e.Target, &ip, &corr, &meta); err != nil {
			return nil, 0, err
		}
		e.ActorID = aid
		e.IP = ip
		e.CorrelationID = corr
		if len(meta) > 0 {
			json.Unmarshal(meta, &e.Meta)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	next := int64(0)
	if len(out) > f.Limit {
		next = out[f.Limit].ID
		out = out[:f.Limit]
	}
	return out, next, nil
}

func itoa(n int) string { return strconv.Itoa(n) }
