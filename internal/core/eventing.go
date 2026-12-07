package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/events"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// InitEvents creates the bus on q and registers the event persister.
func (s *Service) InitEvents(q events.Queue) *events.Bus {
	b := events.NewBus(q)
	b.Register("persister", s.persistEvent)
	b.Register("webhook", s.deliverEventWebhook)
	s.Bus = b
	return b
}

// RedriveOutbox resets a dead-lettered outbox row for another delivery attempt.
func (s *Service) RedriveOutbox(ctx context.Context, wsID string, seq int64) error {
	tag, err := s.DB.Exec(ctx, `update flutics.event_outbox set dead_letter = false, processed_at = null, attempts = 0, last_error = null, available_at = now()
		where seq = $1 and dead_letter = true and event->>'workspace_id' = $2`, seq, wsID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if s.Bus != nil {
		if ob, ok := s.Bus.Queue().(*events.Outbox); ok {
			ob.Wake()
		}
	}
	return nil
}

func nullUUID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// persistEvent writes every event to flutics.events (idempotent by id).
func (s *Service) persistEvent(ctx context.Context, ev events.Event, _ int) error {
	actor := ev.Actor.Email
	if actor == "" {
		actor = ev.Actor.Kind
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.events(id, org_id, workspace_id, app_id, app, type, payload, actor_id, actor, created_at)
		values ($1, (select w.org_id from flutics.workspaces w where w.id = $2::uuid), $2::uuid, (select id from flutics.apps where id = $3::uuid), $4, $5, $6, $7, $8, $9)
		on conflict (id) do nothing`,
		ev.ID, ev.WorkspaceID, nullUUID(ev.AppID), ev.App, ev.Type, []byte(ev.Payload), nullUUID(ev.Actor.ID), actor, ev.CreatedAt)
	return err
}

// Emit publishes a platform event (no-op when the bus is disabled). It never
// fails the caller: events are a log, not part of the transaction.
func (s *Service) Emit(ctx context.Context, wsID, appID, appSlug, typ, actorID string, payload map[string]any) {
	if s.Bus == nil {
		return
	}
	s.emitAs(ctx, wsID, appID, appSlug, typ, s.actorFor(ctx, actorID), payload)
}

func (s *Service) emitAs(ctx context.Context, wsID, appID, appSlug, typ string, actor events.Actor, payload map[string]any) {
	if s.Bus == nil {
		return
	}
	b, _ := json.Marshal(payload)
	s.Bus.Publish(context.WithoutCancel(ctx), events.Event{WorkspaceID: wsID, AppID: appID, App: appSlug, Type: typ, Payload: b, Actor: actor})
}

// emitTx records an event in tx (transactional outbox): it is dispatched only
// if tx commits, and survives a crash after the commit. With a queue that
// cannot join the transaction, the returned function publishes it; callers
// run it after a successful commit.
func (s *Service) emitTx(ctx context.Context, tx pgx.Tx, wsID, appID, appSlug, typ string, actor events.Actor, payload map[string]any) (func(), error) {
	if s.Bus == nil {
		return func() {}, nil
	}
	b, _ := json.Marshal(payload)
	return s.Bus.PublishTx(ctx, tx, events.Event{WorkspaceID: wsID, AppID: appID, App: appSlug, Type: typ, Payload: b, Actor: actor})
}

// actorFor resolves the event actor for a user id ("" = system).
func (s *Service) actorFor(ctx context.Context, userID string) events.Actor {
	actor := events.Actor{ID: userID, Kind: "user"}
	if userID == "" {
		actor.Kind = "system"
	} else if u, err := s.GetUser(ctx, userID); err == nil {
		actor.Email = u.Email
	}
	return actor
}

// EventRow is a persisted event.
type EventRow struct {
	ID        string          `json:"id"`
	App       string          `json:"app"`
	AppName   string          `json:"app_name,omitempty"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	Actor     string          `json:"actor"`
	CreatedAt time.Time       `json:"created_at"`
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	Type, App, Q string
	Before       *time.Time
	Limit        int
}

const eventCols = `e.id, e.app, coalesce(a.name, ''), e.type, e.payload, e.actor, e.created_at`

func scanEvents(rows pgx.Rows) ([]*EventRow, error) {
	defer rows.Close()
	out := []*EventRow{}
	for rows.Next() {
		e := &EventRow{}
		var p []byte
		if err := rows.Scan(&e.ID, &e.App, &e.AppName, &e.Type, &p, &e.Actor, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = p
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListEvents returns recent events in a workspace, newest first.
func (s *Service) ListEvents(ctx context.Context, wsID string, f EventFilter) ([]*EventRow, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where := []string{"e.workspace_id = $1"}
	args := []any{wsID}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Type != "" {
		if p, ok := strings.CutSuffix(f.Type, ".*"); ok {
			add("e.type like $%d", p+".%")
		} else {
			add("e.type = $%d", f.Type)
		}
	}
	if f.App != "" {
		add("e.app = $%d", f.App)
	}
	if f.Q != "" {
		// Substring match served by the trigram indexes (migration 0070); an exact
		// id compare keeps the id branch indexable too.
		if _, err := uuid.Parse(f.Q); err == nil && len(f.Q) == 36 {
			add("(e.payload::text ilike '%%' || $%d || '%%' or e.actor ilike '%%' || $%[1]d || '%%' or e.id = $%[1]d::uuid)", f.Q)
		} else {
			add("(e.payload::text ilike '%%' || $%d || '%%' or e.actor ilike '%%' || $%[1]d || '%%')", f.Q)
		}
	}
	if f.Before != nil {
		add("e.created_at < $%d", *f.Before)
	}
	args = append(args, f.Limit)
	rows, err := s.DB.Query(ctx, `select `+eventCols+` from flutics.events e left join flutics.apps a on a.id = e.app_id
		where `+strings.Join(where, " and ")+fmt.Sprintf(` order by e.created_at desc limit $%d`, len(args)), args...)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// EventTypes lists distinct event types and apps seen in a workspace (filters).
func (s *Service) EventTypes(ctx context.Context, wsID string) (map[string][]string, error) {
	out := map[string][]string{"types": {}, "apps": {}}
	for key, sql := range map[string]string{
		"types": `select distinct type from flutics.events where workspace_id = $1 order by 1`,
		"apps":  `select distinct app from flutics.events where workspace_id = $1 and app <> '' order by 1`,
	} {
		rows, err := s.DB.Query(ctx, sql, wsID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var v string
			rows.Scan(&v)
			out[key] = append(out[key], v)
		}
		rows.Close()
	}
	return out, nil
}

// GetEvent returns one event.
func (s *Service) GetEvent(ctx context.Context, wsID, id string) (*EventRow, error) {
	if !uuidLike(id) {
		return nil, ErrNotFound
	}
	rows, err := s.DB.Query(ctx, `select `+eventCols+` from flutics.events e left join flutics.apps a on a.id = e.app_id where e.workspace_id = $1 and e.id = $2`, wsID, id)
	if err != nil {
		return nil, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return nil, err
	}
	if len(evs) == 0 {
		return nil, ErrNotFound
	}
	return evs[0], nil
}
