package core

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

type requestMetaKey struct{}
type agentCallKey struct{}

// WithAgentCall marks a context as an MCP/agent tool call. The MCP loopback
// sets it on the in-process API request so audits and action.executed events
// say "via agent" even though the API sees an ordinary PAT.
func WithAgentCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentCallKey{}, true)
}

// IsAgentCall reports whether ctx belongs to an agent tool call.
func IsAgentCall(ctx context.Context) bool {
	v, _ := ctx.Value(agentCallKey{}).(bool)
	return v
}

// RequestMeta is attached to HTTP (and derived) contexts for audit rows.
type RequestMeta struct {
	CorrelationID string
	IP            string
	UserAgent     string
	ActorKind     string // session | pat | app | mcp
	TokenID       string
	TokenName     string
	UserID        string // set after authentication (access logs)
	AppSlug       string // when known from route or principal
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

// Audit appends a security-relevant row to flutics.audit_events.
func (s *Service) Audit(ctx context.Context, wsID, actorID, actor, action, target string, meta map[string]any) {
	s.recordAudit(ctx, wsID, actorID, actor, action, target, "ok", 0, meta)
}

// AuditDenied records a permission or policy denial.
func (s *Service) AuditDenied(ctx context.Context, wsID, actorID, action, target string, httpStatus int, meta map[string]any) {
	s.recordAudit(ctx, wsID, actorID, "", action, target, "denied", httpStatus, meta)
}

// AuditWithOutcome records an audit row whose details include outcome (ok, error,
// rate_limited, forbidden, …). The stored row outcome is ok, denied, or error.
func (s *Service) AuditWithOutcome(ctx context.Context, wsID, actorID, action, target, outcome string, httpStatus int, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{}
	}
	meta["outcome"] = outcome
	rowOutcome := "error"
	switch outcome {
	case "ok":
		rowOutcome = "ok"
	case "forbidden":
		rowOutcome = "denied"
	}
	s.recordAudit(ctx, wsID, actorID, "", action, target, rowOutcome, httpStatus, meta)
}

func (s *Service) recordAudit(ctx context.Context, wsID, actorID, actor, action, target, outcome string, httpStatus int, meta map[string]any) {
	rm := RequestMetaFrom(ctx)
	var ws, aid *string
	if wsID != "" {
		ws = &wsID
	}
	if actorID != "" {
		aid = &actorID
	}
	if meta == nil {
		meta = map[string]any{}
	}
	kind := normalizeActorKind(ctx, actor, "user")
	if rm.TokenID != "" {
		meta["token_id"] = rm.TokenID
	}
	if rm.TokenName != "" {
		meta["token_name"] = rm.TokenName
	}
	if actor != "" {
		meta["actor_name"] = actor
	}
	tt, tid, app := splitTarget(action, target)
	orgID := ""
	if oid, err := s.OrgID(ctx); err == nil {
		orgID = oid.String()
	}
	row := auditEventRow{
		OrgID:       orgID,
		WorkspaceID: ws,
		ActorID:     aid,
		ActorKind:   kind,
		IP:          rm.IP,
		UserAgent:   rm.UserAgent,
		Action:      action,
		TargetType:  tt,
		TargetID:    tid,
		AppSlug:     app,
		RequestID:   rm.CorrelationID,
		Outcome:     outcome,
		HTTPStatus:  httpStatus,
		Details:     meta,
	}
	s.enqueueAudit(row)
}

// AuditEntry is one row from flutics.audit_events (API shape).
type AuditEntry struct {
	ID            int64          `json:"id"`
	At            time.Time      `json:"at"`
	ActorID       *string        `json:"actor_id,omitempty"`
	Actor         string         `json:"actor"`
	ActorKind     string         `json:"actor_kind,omitempty"`
	Action        string         `json:"action"`
	Target        string         `json:"target"`
	TargetType    string         `json:"target_type,omitempty"`
	TargetID      string         `json:"target_id,omitempty"`
	AppSlug       string         `json:"app_slug,omitempty"`
	IP            *string        `json:"ip,omitempty"`
	CorrelationID *string        `json:"correlation_id,omitempty"`
	Outcome       string         `json:"outcome,omitempty"`
	HTTPStatus    *int           `json:"http_status,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
}

// AuditFilter lists audit rows (newest first).
type AuditFilter struct {
	WorkspaceID string
	Action      string
	Actor       string
	ActorKind   string // user | mcp | service | external | anonymous | hook
	Agent       bool   // mcp calls and agent.call/mcp.tool actions
	Client      string // OAuth client or MCP client name/id
	AppSlug     string
	Outcome     string
	From        *time.Time
	To          *time.Time
	Limit       int
	Cursor      int64
}

// ListAudit returns audit rows matching f and a next cursor (0 when done).
func (s *Service) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEntry, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	return s.listAuditRows(ctx, f)
}

// GetAuditEvent returns one audit row by id (workspace optional filter).
func (s *Service) GetAuditEvent(ctx context.Context, id int64, workspaceID string) (*AuditEntry, error) {
	q := `select e.id, e.ts, e.actor_id::text, coalesce(e.details->>'actor_name', u.name, 'system'),
		e.actor_kind, e.action,
		case when e.target_type <> '' then e.app_slug || '.' || e.target_type || ':' || e.target_id
		     when e.app_slug <> '' then e.app_slug || '.' || e.target_id
		     else e.target_id end,
		e.target_type, e.target_id, coalesce(e.app_slug,''), e.ip, e.request_id, e.outcome, e.http_status,
		coalesce(e.details,'{}'::jsonb)
		from flutics.audit_events e
		left join flutics.users u on u.id = e.actor_id
		where e.id = $1`
	args := []any{id}
	if workspaceID != "" {
		q += ` and e.workspace_id = $2`
		args = append(args, workspaceID)
	}
	var e AuditEntry
	var aid, ip, corr *string
	var appSlug string
	var httpSt *int32
	var meta []byte
	err := s.DB.QueryRow(ctx, q, args...).Scan(&e.ID, &e.At, &aid, &e.Actor, &e.ActorKind, &e.Action, &e.Target,
		&e.TargetType, &e.TargetID, &appSlug, &ip, &corr, &e.Outcome, &httpSt, &meta)
	if err != nil {
		if noRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	e.ActorID = aid
	e.IP = ip
	e.CorrelationID = corr
	e.AppSlug = appSlug
	if httpSt != nil {
		n := int(*httpSt)
		e.HTTPStatus = &n
	}
	if len(meta) > 0 {
		json.Unmarshal(meta, &e.Meta)
	}
	return &e, nil
}

func (s *Service) listAuditRows(ctx context.Context, f AuditFilter) ([]AuditEntry, int64, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	q := `select e.id, e.ts, e.actor_id::text, coalesce(e.details->>'actor_name', u.name, 'system'),
		e.actor_kind, e.action,
		case when e.target_type <> '' then coalesce(e.app_slug,'') || case when e.app_slug <> '' then '.' else '' end || e.target_type || ':' || e.target_id
		     when e.app_slug <> '' then e.app_slug || '.' || e.target_id
		     else e.target_id end,
		e.target_type, e.target_id, coalesce(e.app_slug,''), e.ip, e.request_id, e.outcome, e.http_status,
		coalesce(e.details,'{}'::jsonb)
		from flutics.audit_events e
		left join flutics.users u on u.id = e.actor_id where true`
	args := []any{}
	n := 1
	if f.WorkspaceID != "" {
		q += ` and e.workspace_id = $` + itoa(n)
		args = append(args, f.WorkspaceID)
		n++
	}
	if f.Action != "" {
		q += ` and e.action = $` + itoa(n)
		args = append(args, f.Action)
		n++
	}
	if f.AppSlug != "" {
		q += ` and e.app_slug = $` + itoa(n)
		args = append(args, f.AppSlug)
		n++
	}
	if f.Outcome != "" {
		q += ` and e.outcome = $` + itoa(n)
		args = append(args, f.Outcome)
		n++
	}
	if f.ActorKind != "" {
		q += ` and e.actor_kind = $` + itoa(n)
		args = append(args, f.ActorKind)
		n++
	}
	if f.Agent {
		q += ` and (e.actor_kind = 'mcp' or e.action in ('agent.call', 'mcp.tool'))`
	}
	if f.Client != "" {
		q += ` and (coalesce(e.details->>'client_name','') ilike $` + itoa(n) + ` or coalesce(e.details->>'client_id','') ilike $` + itoa(n) + `)`
		args = append(args, "%"+f.Client+"%")
		n++
	}
	if f.Actor != "" {
		q += ` and (coalesce(e.details->>'actor_name', u.name, '') ilike $` + itoa(n) + ` or coalesce(u.email,'') ilike $` + itoa(n) + `)`
		args = append(args, "%"+f.Actor+"%")
		n++
	}
	if f.From != nil {
		q += ` and e.ts >= $` + itoa(n)
		args = append(args, *f.From)
		n++
	}
	if f.To != nil {
		q += ` and e.ts < $` + itoa(n)
		args = append(args, *f.To)
		n++
	}
	if f.Cursor > 0 {
		q += ` and e.id < $` + itoa(n)
		args = append(args, f.Cursor)
		n++
	}
	q += ` order by e.id desc limit $` + itoa(n)
	args = append(args, limit+1)

	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var aid, ip, corr *string
		var appSlug string
		var httpSt *int32
		var meta []byte
		if err := rows.Scan(&e.ID, &e.At, &aid, &e.Actor, &e.ActorKind, &e.Action, &e.Target,
			&e.TargetType, &e.TargetID, &appSlug, &ip, &corr, &e.Outcome, &httpSt, &meta); err != nil {
			return nil, 0, err
		}
		e.ActorID = aid
		e.IP = ip
		e.CorrelationID = corr
		e.AppSlug = appSlug
		if httpSt != nil {
			v := int(*httpSt)
			e.HTTPStatus = &v
		}
		if len(meta) > 0 {
			json.Unmarshal(meta, &e.Meta)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	next := int64(0)
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

// ListAuditEventTypes returns distinct action names for a workspace.
func (s *Service) ListAuditEventTypes(ctx context.Context, wsID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select distinct action from flutics.audit_events where workspace_id = $1 order by 1`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func itoa(n int) string { return strconv.Itoa(n) }
