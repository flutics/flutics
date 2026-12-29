package core

import (
	"context"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/jackc/pgx/v5"
)

// Workspace admin view and controls for app events. Payloads are never returned:
// they are app rows, and workspace permissions do not grant reading those.

type EventType struct {
	Type          string     `json:"type"`
	Events        int64      `json:"events"`
	LastAt        *time.Time `json:"last_at"`
	Subscriptions int        `json:"subscriptions"`
}

type EventSubscription struct {
	ID            string `json:"id"`
	App           string `json:"app"`
	EventType     string `json:"event_type"`
	Action        string `json:"action"`
	Enabled       bool   `json:"enabled"`
	Active        bool   `json:"active"` // still declared by the app's manifest
	Done          int64  `json:"done"`
	Pending       int64  `json:"pending"` // waiting or running
	Retrying      int64  `json:"retrying"`
	Dead          int64  `json:"dead"`
	Parked        int64  `json:"parked"`
	OldestPending int64  `json:"oldest_pending_seconds"`
	// The latest delivery that finished, done or dead; empty before the first.
	LastRunAt  *time.Time `json:"last_run_at"`
	LastStatus string     `json:"last_status"`
}

type EventOverview struct {
	Types         []EventType         `json:"types"`
	Subscriptions []EventSubscription `json:"subscriptions"`
}

type EventDelivery struct {
	ID             string    `json:"id"`
	EventID        string    `json:"event_id"`
	EventType      string    `json:"event_type"`
	Subject        string    `json:"subject"`
	CorrelationID  string    `json:"correlation_id"`
	SubscriptionID string    `json:"subscription_id"`
	App            string    `json:"app"`
	Action         string    `json:"action"`
	Status         string    `json:"status"`
	Attempts       int       `json:"attempts"`
	Deduplicated   bool      `json:"deduplicated"`
	LastError      *string   `json:"last_error"`
	NextAttemptAt  time.Time `json:"next_attempt_at"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (s *Service) EventOverview(ctx context.Context, wsID string) (*EventOverview, error) {
	rows, err := s.DB.Query(ctx, `with ev as (
			select type, count(*) as n, max(created_at) as last from flutics.app_events where workspace_id = $1 group by type),
		sub as (
			select event_type as type, count(*) filter (where active) as subs from flutics.event_subscriptions where workspace_id = $1 group by event_type)
		select type, coalesce(ev.n, 0), ev.last, coalesce(sub.subs, 0) from ev full join sub using (type) order by type`, wsID)
	if err != nil {
		return nil, err
	}
	out := &EventOverview{}
	if out.Types, err = pgx.CollectRows(rows, pgx.RowToStructByPos[EventType]); err != nil {
		return nil, err
	}
	// shortcut: counts every retained delivery; keep counters if retention
	// leaves too many to count on each request.
	rows, err = s.DB.Query(ctx, `select s.id::text, a.slug, s.event_type, s.action, s.enabled, s.active,
			count(d.id) filter (where d.status = 'done'),
			count(d.id) filter (where d.status in ('pending','running')),
			count(d.id) filter (where d.status = 'retrying'),
			count(d.id) filter (where d.status = 'dead'),
			count(d.id) filter (where d.status = 'parked'),
			coalesce(extract(epoch from now() - min(d.created_at) filter (where d.status in ('pending','running','retrying'))), 0)::bigint,
			max(d.updated_at) filter (where d.status in ('done','dead')),
			coalesce((array_agg(d.status order by d.updated_at desc) filter (where d.status in ('done','dead')))[1], '')
		from flutics.event_subscriptions s join flutics.apps a on a.id = s.consumer_app_id
		left join flutics.event_deliveries d on d.subscription_id = s.id
		where s.workspace_id = $1
		group by s.id, a.slug order by s.event_type, a.slug, s.action`, wsID)
	if err != nil {
		return nil, err
	}
	out.Subscriptions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[EventSubscription])
	return out, err
}

// EventDeliveries lists a workspace's deliveries in one status, newest first.
func (s *Service) EventDeliveries(ctx context.Context, wsID, status string, limit int) ([]EventDelivery, error) {
	switch status {
	case "":
		status = "dead"
	case "pending", "running", "retrying", "done", "dead", "parked":
	default:
		return nil, errf(400, "unknown status %q", status)
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.Query(ctx, `select d.id::text, e.id::text, e.type, e.subject, d.correlation_id, s.id::text, a.slug, s.action,
			d.status, d.attempts, d.deduplicated, d.last_error, d.next_attempt_at, d.created_at, d.updated_at
		from flutics.event_deliveries d
		join flutics.app_events e on e.id = d.event_id
		join flutics.event_subscriptions s on s.id = d.subscription_id
		join flutics.apps a on a.id = d.consumer_app_id
		where d.workspace_id = $1 and d.status = $2
		order by d.updated_at desc, d.seq desc limit $3`, wsID, status, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EventDelivery])
}

// SetEventSubscription pauses or resumes a subscription. Deliveries keep
// accumulating while it is paused.
func (s *Service) SetEventSubscription(ctx context.Context, wsID, id string, enabled bool, actorID string) error {
	if !uuidLike(id) {
		return ErrNotFound
	}
	tag, err := s.DB.Exec(ctx, `update flutics.event_subscriptions set enabled = $3 where workspace_id = $1 and id = $2`, wsID, id, enabled)
	if err != nil {
		return mapPgErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	action := "events.subscription.pause"
	if enabled {
		action = "events.subscription.resume"
	}
	s.Audit(ctx, wsID, actorID, "", action, id, nil)
	return cluster.Notify(ctx, s.DB, cluster.ChanDeliveries, "")
}

// RetryEventDelivery gives a dead delivery a fresh set of attempts. Calls it
// already applied are not repeated.
func (s *Service) RetryEventDelivery(ctx context.Context, wsID, id, actorID string) error {
	if !uuidLike(id) {
		return ErrNotFound
	}
	var status string
	var active, retried bool
	err := s.DB.QueryRow(ctx, `with cur as (
			select d.id, d.status, s.active from flutics.event_deliveries d
			join flutics.event_subscriptions s on s.id = d.subscription_id
			where d.workspace_id = $1 and d.id = $2 for share of s for update of d), -- subscription first, as publish does
		upd as (
			update flutics.event_deliveries d set status = 'pending', attempts = 0, next_attempt_at = now(), locked_until = null, created_at = now(), updated_at = now()
			from cur where d.id = cur.id and cur.status = 'dead' and cur.active returning d.id)
		select cur.status, cur.active, exists(select 1 from upd) from cur`, wsID, id).Scan(&status, &active, &retried)
	switch {
	case noRows(err):
		return ErrNotFound
	case err != nil:
		return mapPgErr(err)
	case !active:
		return errf(409, "the app no longer declares this subscription")
	case !retried:
		return errf(409, "only a dead delivery can be retried; this one is %s", status)
	}
	s.Audit(ctx, wsID, actorID, "", "events.delivery.retry", id, nil)
	return cluster.Notify(ctx, s.DB, cluster.ChanDeliveries, "")
}

// ReplayEvent delivers an event again to every declared subscription of its type
// and reports how many deliveries it queued. Finished ones start over, so
// consumers must recognize a repeat; unfinished ones are left alone.
func (s *Service) ReplayEvent(ctx context.Context, wsID, eventID, actorID string) (int64, error) {
	if !uuidLike(eventID) {
		return 0, ErrNotFound
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	// A no-op update, not just a lock: a prune already running then leaves the
	// new row version alone.
	var typ string
	err = tx.QueryRow(ctx, `update flutics.app_events set depth = depth where workspace_id = $1 and id = $2 returning type`, wsID, eventID).Scan(&typ)
	if noRows(err) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapPgErr(err)
	}
	// A replay would repeat a user's finished action in their name.
	if strings.HasPrefix(typ, queuePrefix) {
		return 0, errf(409, "queued actions cannot be replayed; retry a dead delivery instead")
	}
	// The share locks keep a publish from removing a subscription mid-replay;
	// taken in id order, as publish does.
	if _, err := tx.Exec(ctx, `select 1 from flutics.event_subscriptions s
		join flutics.app_events e on e.workspace_id = s.workspace_id and e.type = s.event_type
		where e.id = $1 order by s.id for share of s`, eventID); err != nil {
		return 0, mapPgErr(err)
	}
	tag, err := tx.Exec(ctx, `insert into flutics.event_deliveries as d (org_id, workspace_id, event_id, subscription_id, consumer_app_id, correlation_id, seq)
		select e.org_id, e.workspace_id, e.id, s.id, s.consumer_app_id, e.correlation_id, e.seq
		from flutics.app_events e
		join flutics.event_subscriptions s on s.workspace_id = e.workspace_id and s.event_type = e.type and s.active
		where e.workspace_id = $1 and e.id = $2
		on conflict (event_id, subscription_id) do update set status = 'pending', attempts = 0, applied = '{}', deduplicated = false,
			last_error = null, next_attempt_at = now(), locked_until = null, created_at = now(), updated_at = now()
		where d.status in ('done','dead','parked')`, wsID, eventID)
	if err != nil {
		return 0, mapPgErr(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.Audit(ctx, wsID, actorID, "", "events.replay", eventID, map[string]any{"deliveries": tag.RowsAffected()})
	return tag.RowsAffected(), cluster.Notify(ctx, s.DB, cluster.ChanDeliveries, "")
}

// pruneAppEvents deletes events older than days that have nothing left to do:
// no waiting or dead delivery, and none touched within the window.
type PublishedEventSummary struct {
	Type          string    `json:"type"`
	Subject       string    `json:"subject"`
	CorrelationID string    `json:"correlation_id"`
	CreatedAt     time.Time `json:"created_at"`
}

// EventOwnSubscriptions lists this app's subscriptions with delivery counters.
func (s *Service) EventOwnSubscriptions(ctx context.Context, wsID, appID string) ([]EventSubscription, error) {
	rows, err := s.DB.Query(ctx, `select s.id::text, a.slug, s.event_type, s.action, s.enabled, s.active,
			count(d.id) filter (where d.status = 'done'),
			count(d.id) filter (where d.status in ('pending','running')),
			count(d.id) filter (where d.status = 'retrying'),
			count(d.id) filter (where d.status = 'dead'),
			count(d.id) filter (where d.status = 'parked'),
			coalesce(extract(epoch from now() - min(d.created_at) filter (where d.status in ('pending','running','retrying'))), 0)::bigint,
			max(d.updated_at) filter (where d.status in ('done','dead')),
			coalesce((array_agg(d.status order by d.updated_at desc) filter (where d.status in ('done','dead')))[1], '')
		from flutics.event_subscriptions s join flutics.apps a on a.id = s.consumer_app_id
		left join flutics.event_deliveries d on d.subscription_id = s.id
		where s.workspace_id = $1 and s.consumer_app_id = $2
		group by s.id, a.slug order by s.event_type, s.action`, wsID, appID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EventSubscription])
}

// EventOwnDeliveries returns recent deliveries to this app and events it published (no payloads).
func (s *Service) EventOwnDeliveries(ctx context.Context, wsID, appID, status string, limit int) ([]EventDelivery, []PublishedEventSummary, error) {
	if status != "" && status != "pending" && status != "running" && status != "retrying" && status != "done" && status != "dead" && status != "parked" {
		return nil, nil, errf(400, "unknown status %q", status)
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `select d.id::text, e.id::text, e.type, e.subject, d.correlation_id, s.id::text, a.slug, s.action,
			d.status, d.attempts, d.deduplicated, d.last_error, d.next_attempt_at, d.created_at, d.updated_at
		from flutics.event_deliveries d
		join flutics.app_events e on e.id = d.event_id
		join flutics.event_subscriptions s on s.id = d.subscription_id
		join flutics.apps a on a.id = d.consumer_app_id
		where d.workspace_id = $1 and d.consumer_app_id = $2`
	args := []any{wsID, appID}
	if status != "" {
		q += ` and d.status = $3`
		args = append(args, status)
		q += ` order by d.updated_at desc, d.seq desc limit $4`
		args = append(args, limit)
	} else {
		q += ` order by d.updated_at desc, d.seq desc limit $3`
		args = append(args, limit)
	}
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, nil, err
	}
	deliveries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[EventDelivery])
	if err != nil {
		return nil, nil, err
	}
	prows, err := s.DB.Query(ctx, `select type, subject, correlation_id, created_at
		from flutics.app_events where workspace_id = $1 and publisher_app_id = $2
		order by created_at desc limit $3`, wsID, appID, limit)
	if err != nil {
		return nil, nil, err
	}
	published, err := pgx.CollectRows(prows, pgx.RowToStructByPos[PublishedEventSummary])
	return deliveries, published, err
}

func (s *Service) pruneAppEvents(ctx context.Context, days int) (total int64, err error) {
	err = s.eachOrg(ctx, func(ctx context.Context) error {
		n, err := s.batchDelete(ctx, `delete from flutics.app_events where ctid in (
			select e.ctid from flutics.app_events e where e.created_at < now() - ($1::int * interval '1 day')
			and not exists (select 1 from flutics.event_deliveries d where d.event_id = e.id
				and (d.status in ('pending','running','retrying','dead') or d.updated_at >= now() - ($1::int * interval '1 day')))
			limit $2)`, days)
		total += n
		return err
	})
	return total, err
}
