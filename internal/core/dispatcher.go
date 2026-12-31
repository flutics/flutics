package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

const (
	maxDeliveryAttempts = 6
	// deliveryLease is how long a claimed delivery stays with its worker; a run
	// is cut off before it expires.
	deliveryLease   = 5 * time.Minute
	deliveryTimeout = deliveryLease - 30*time.Second
	// shortcut: fixed worker count, make it a setting when one instance falls behind.
	dispatchWorkers = 4
	// maxWorkersPerOrg keeps one cell org from taking every worker.
	maxWorkersPerOrg = 2
	dispatchPoll     = 5 * time.Second
)

// deliveryBackoff is the wait after attempt n (1-based), before jitter.
var deliveryBackoff = [maxDeliveryAttempts - 1]time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

type delivery struct {
	ID, WorkspaceID, ConsumerAppID, Action string
	Attempts, Depth                        int
	Applied                                []string
	Spec                                   []byte
	Publisher, ActorID                     string
	Event                                  manifest.EventEnvelope
}

// syncSubscriptions records a published manifest's subscriptions, keeping each
// pause switch. Running with groups is a privilege, so the publisher must hold
// them.
func (s *Service) syncSubscriptions(ctx context.Context, tx pgx.Tx, orgID any, wsID, appID string, m *manifest.Manifest, actorID string, perms rbac.Set) error {
	// Lock in id order before touching rows, so a replay cannot deadlock with us.
	if _, err := tx.Exec(ctx, `select 1 from flutics.event_subscriptions where consumer_app_id = $1 order by id for no key update`, appID); err != nil {
		return err
	}
	var held []string
	keep := []string{}
	upsert := func(sub manifest.Subscription) error {
		spec, err := json.Marshal(sub)
		if err != nil {
			return err
		}
		var id string
		if err := tx.QueryRow(ctx, `insert into flutics.event_subscriptions(org_id, workspace_id, consumer_app_id, event_type, action, spec)
			values ($1,$2,$3,$4,$5,$6)
			on conflict (consumer_app_id, event_type, action) do update set spec = excluded.spec, active = true
			returning id`, orgID, wsID, appID, sub.On, sub.Action, spec).Scan(&id); err != nil {
			return err
		}
		keep = append(keep, id)
		return nil
	}
	for _, sub := range m.Subscribes {
		if err := s.requireGroups(ctx, perms, actorID, wsID, &held, "subscribing "+sub.Action, sub.Groups); err != nil {
			return err
		}
		if err := upsert(*sub); err != nil {
			return err
		}
	}
	// A queued action is the app's subscription to its own queue.
	for _, a := range m.Actions {
		if a.Queue {
			if err := upsert(manifest.Subscription{On: queueType(appID, a.ID), Action: a.ID}); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `update flutics.event_subscriptions set active = false where consumer_app_id = $1 and not (id = any($2::uuid[]))`, appID, keep); err != nil {
		return err
	}
	// Waiting deliveries of a removed subscription leave the queue until it is
	// declared again. A running one keeps its claim and parks if it fails.
	if _, err := tx.Exec(ctx, `update flutics.event_deliveries set status = 'parked', updated_at = now()
		where consumer_app_id = $1 and status in ('pending','retrying') and not (subscription_id = any($2::uuid[]))`, appID, keep); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `update flutics.event_deliveries set status = 'pending', next_attempt_at = now(), created_at = now(), updated_at = now()
		where consumer_app_id = $1 and status = 'parked' and subscription_id = any($2::uuid[])`, appID, keep)
	return err
}

// requireGroups lets a manifest run an action with groups and no user only if
// the publisher holds them (or workspaces:update). held caches their groups.
func (s *Service) requireGroups(ctx context.Context, perms rbac.Set, actorID, wsID string, held *[]string, what string, groups []string) error {
	for _, g := range groups {
		if perms.Has(rbac.WorkspacesUpdate) {
			return nil
		}
		if *held == nil {
			if actorID == "" {
				return errf(403, "%s with groups needs a publishing user who holds them", what)
			}
			id, err := s.LoadIdentity(ctx, actorID, wsID)
			if err != nil {
				return err
			}
			*held = lowerAll(id.Groups)
		}
		if !slices.Contains(*held, strings.ToLower(g)) {
			return errf(403, "%s with group %q needs that group or %s", what, g, rbac.WorkspacesUpdate)
		}
	}
	return nil
}

// RunEventDispatcher delivers app events until ctx is canceled. ctx must not be
// a system context: in cell mode the dispatcher scopes itself per org.
func (s *Service) RunEventDispatcher(ctx context.Context, wake <-chan struct{}) {
	var wg sync.WaitGroup
	for range dispatchWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(dispatchPoll)
			defer tick.Stop()
			for {
				if _, err := s.DispatchDeliveries(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("event dispatcher", "err", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-wake:
				case <-tick.C:
				}
			}
		}()
	}
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-tick.C:
			if err := s.observeDeliveries(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("event delivery metrics", "err", err)
			}
		}
	}
}

// EachOrg calls f once with ctx, or in cell mode once per active org, because
// forced RLS hides tenant rows from a context without one.
func (s *Service) EachOrg(ctx context.Context, f func(context.Context) error) error {
	return s.eachOrg(ctx, f)
}

func (s *Service) eachOrg(ctx context.Context, f func(context.Context) error) error {
	if !s.Cfg.Cell.Mode {
		return f(ctx)
	}
	rows, err := s.DB.Query(org.WithSystem(ctx), `select id from flutics.orgs where status = 'active'`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[org.ID])
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		errs = append(errs, f(org.WithContext(ctx, id)))
	}
	return errors.Join(errs...)
}

// DispatchDeliveries runs due deliveries until none is left and reports how
// many it ran.
func (s *Service) DispatchDeliveries(ctx context.Context) (int, error) {
	total := 0
	for {
		n := 0
		err := s.eachOrg(ctx, func(ctx context.Context) error {
			if id, ok := org.FromContext(ctx); ok && s.Cfg.Cell.Mode {
				// shortcut: a per-instance cap, so two stuck orgs can still hold
				// every worker; move to a pool with fair queuing if that happens.
				v, _ := s.dispatchSlots.LoadOrStore(id, make(chan struct{}, maxWorkersPerOrg))
				slot := v.(chan struct{})
				select {
				case slot <- struct{}{}:
					defer func() { <-slot }()
				default:
					return nil
				}
			}
			// One per org per pass, so a busy org cannot starve the others.
			d, err := s.claimDelivery(ctx)
			if err != nil || d == nil {
				return err
			}
			n++
			return s.runDelivery(ctx, d)
		})
		total += n
		if err != nil || n == 0 || ctx.Err() != nil {
			return total, err
		}
	}
}

// claimDelivery leases the longest-due delivery. Deliveries of one consumer with
// the same correlation id run in event order; a dead one no longer blocks.
// shortcut: due rows held back by a pause or by a waiting earlier event are
// stepped over one by one; track a head per correlation if backlogs get there.
func (s *Service) claimDelivery(ctx context.Context) (*delivery, error) {
	d := &delivery{}
	var at time.Time
	var data string
	err := s.DB.QueryRow(ctx, `with claimed as (
			update flutics.event_deliveries d set status = 'running', attempts = d.attempts + 1,
				locked_until = now() + $1::interval, updated_at = now()
			where d.id = (
				select c.id from flutics.event_deliveries c
				join flutics.event_subscriptions s on s.id = c.subscription_id and s.enabled and s.active
				where c.status in ('pending','running','retrying') and c.next_attempt_at <= now()
				and (c.status <> 'running' or c.locked_until < now())
				and (c.correlation_id = '' or not exists (
					select 1 from flutics.event_deliveries p
					join flutics.event_subscriptions ps on ps.id = p.subscription_id and ps.active
					where p.consumer_app_id = c.consumer_app_id and p.correlation_id = c.correlation_id and p.seq < c.seq
						and p.status in ('pending','running','retrying')))
				order by c.next_attempt_at, c.seq limit 1 for update of c skip locked)
			returning d.*)
		select c.id, c.workspace_id::text, c.consumer_app_id, c.attempts, c.applied, s.action, s.spec, e.publisher, e.depth,
			e.id::text, e.type, e.created_at, e.subject, e.correlation_id, e.data::text, coalesce(e.actor_id::text, '')
		from claimed c join flutics.event_subscriptions s on s.id = c.subscription_id
		join flutics.app_events e on e.id = c.event_id`, deliveryLease.String()).
		Scan(&d.ID, &d.WorkspaceID, &d.ConsumerAppID, &d.Attempts, &d.Applied, &d.Action, &d.Spec, &d.Publisher, &d.Depth,
			&d.Event.ID, &d.Event.Type, &at, &d.Event.Subject, &d.Event.CorrelationID, &data, &d.ActorID)
	if noRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&d.Event.Data); err != nil {
		return nil, err // the lease expires and the attempt counts
	}
	d.Event.Source = "app:" + d.Publisher
	d.Event.Time = at.UTC().Format(time.RFC3339Nano)
	return d, nil
}

// runDelivery executes a claimed delivery and records the outcome.
func (s *Service) runDelivery(ctx context.Context, d *delivery) error {
	var dedup bool
	var err error
	status, outcome, msg, wait, attempts := "done", "ok", "", time.Duration(0), d.Attempts
	if d.Attempts > maxDeliveryAttempts {
		err = errors.New("the lease expired on the last attempt")
	} else {
		sc := QuotaScope{WorkspaceID: d.WorkspaceID}
		over, qerr := s.overQuota(ctx, "workspace", d.WorkspaceID, sc, QuotaDeliveriesPerMinute, 1)
		if qerr == nil && !over {
			// Another dispatcher may have taken the last slot since the read.
			if qerr = s.ConsumeQuota(ctx, "workspace", d.WorkspaceID, sc, QuotaDeliveriesPerMinute, 1); qerr != nil {
				var ce *Error
				if errors.As(qerr, &ce) && ce.Code == "rate_limited" {
					over, qerr = true, nil
				}
			}
		}
		if qerr != nil {
			err = qerr
		} else if over {
			now := time.Now().UTC()
			wait = now.Truncate(time.Minute).Add(time.Minute).Sub(now)
			if wait < time.Second {
				wait = time.Minute
			}
			status, outcome, msg, attempts = "retrying", "deferred", "deferred: workspace deliveries_per_minute quota exceeded", d.Attempts-1
		} else {
			runCtx, cancel := context.WithTimeout(context.WithValue(ctx, eventDepthKey{}, d.Depth+1), deliveryTimeout)
			dedup, err = s.deliver(runCtx, d)
			cancel()
		}
	}
	if outcome != "deferred" {
		switch {
		case err == nil && dedup:
			outcome = "deduplicated"
		case err == nil:
		case err != nil && ctx.Err() != nil:
			status, outcome, msg, attempts = "retrying", "interrupted", err.Error(), d.Attempts-1
		case err != nil && (d.Attempts >= maxDeliveryAttempts || errors.Is(err, manifest.ErrTooManyItems)):
			status, outcome, msg = "dead", "dead", err.Error()
		case err != nil:
			status, outcome, msg = "retrying", "retry", err.Error()
			wait = time.Duration(float64(deliveryBackoff[d.Attempts-1]) * (0.8 + 0.4*rand.Float64()))
		}
	}
	if len(msg) > 1000 {
		msg = strings.ToValidUTF8(msg[:1000], "")
	}
	// Record the outcome even when the server is shutting down.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	tag, uerr := s.DB.Exec(end, `update flutics.event_deliveries d set status = case when $3::text = 'retrying'
			and not (select s.active from flutics.event_subscriptions s where s.id = d.subscription_id for share) then 'parked' else $3::text end, last_error = nullif($4, ''), deduplicated = deduplicated or $5,
		next_attempt_at = now() + $6::interval, attempts = $7, locked_until = null, updated_at = now()
		where id = $1 and status = 'running' and attempts = $2`, d.ID, d.Attempts, status, msg, dedup, wait.String(), attempts)
	if uerr != nil {
		return uerr
	}
	if tag.RowsAffected() == 0 {
		return nil // another worker took the lease over; its outcome counts
	}
	metrics.EventDeliveries.WithLabelValues(d.ConsumerAppID, d.Action, outcome).Inc()
	attrs := []any{"delivery", d.ID, "event", d.Event.ID, "type", d.Event.Type, "app", d.ConsumerAppID, "action", d.Action, "attempt", d.Attempts}
	switch outcome {
	case "dead":
		slog.Error("event delivery dead", append(attrs, "err", msg)...)
	case "interrupted":
		slog.Info("event delivery interrupted by shutdown", attrs...)
	case "retry":
		slog.Warn("event delivery failed; will retry", append(attrs, "err", msg, "in", wait.Round(time.Second))...)
	case "deferred":
		slog.Info("event delivery deferred", append(attrs, "in", wait.Round(time.Second))...)
	default:
		slog.Info("event delivered", append(attrs, "outcome", outcome)...)
	}
	return nil
}

// deliver calls the subscribed action once per call the event expands to,
// skipping calls an earlier attempt already applied.
func (s *Service) deliver(ctx context.Context, d *delivery) (dedup bool, err error) {
	var sub manifest.Subscription
	if err := json.Unmarshal(d.Spec, &sub); err != nil {
		return false, err
	}
	rt, err := s.runtimeFor(ctx, d.ConsumerAppID)
	if err != nil {
		return false, err
	}
	var a *manifest.Action
	var id *Identity
	var calls []manifest.SubscriptionCall
	if strings.HasPrefix(d.Event.Type, queuePrefix) {
		// A queued action: the stored arguments, run as the user who sent them.
		if a = rt.M.Action(d.Action); a == nil || !a.Queue {
			return false, fmt.Errorf("%s no longer queues the action %q", rt.Slug, d.Action)
		}
		if id, err = s.queueIdentity(ctx, rt, a, d.ActorID); err != nil {
			return false, err
		}
		calls = []manifest.SubscriptionCall{{Key: "q", Args: d.Event.Data}}
	} else {
		a = rt.M.Action(d.Action)
		e := rt.M.Export(d.Action)
		if a == nil || e == nil || e.Kind != "action" {
			return false, fmt.Errorf("%s no longer exports the action %q", rt.Slug, d.Action)
		}
		_, _, st, err := accessVia(ctx, s.DB, rt.AppID, rt.WorkspaceID, e, d.Publisher, rt.WorkspaceID, rt.WorkspaceSlug)
		if err != nil {
			return false, err
		}
		if st != "approved" {
			return false, fmt.Errorf("%s is not shared with %s", d.Action, d.Publisher)
		}
		if calls, err = sub.Calls(&d.Event); err != nil {
			return false, err
		}
		// No user: the action runs with exactly the groups the subscription declares.
		id = &Identity{Name: "events", Kind: "internal", Groups: lowerAll(sub.Groups)}
	}
	for _, call := range calls {
		if slices.Contains(d.Applied, call.Key) {
			continue
		}
		already, err := s.deliverCall(ctx, rt, a, id, d, call)
		if err != nil {
			return dedup, err
		}
		dedup = dedup || already
	}
	return dedup, nil
}

func (s *Service) deliverCall(ctx context.Context, rt *appRuntime, a *manifest.Action, id *Identity, d *delivery, call manifest.SubscriptionCall) (already bool, err error) {
	start := time.Now()
	defer func() { metrics.ObserveAction(rt.AppID, a.ID, start, err) }()
	base := s.actionEvent(rt, rt, a, id)
	// The mark commits with the action's own writes, so a retry cannot apply a
	// call twice. Webhooks have no transaction: they are at-least-once.
	emit := func(ctx context.Context, tx pgx.Tx, res *Result) (func(), error) {
		after, err := base(ctx, tx, res)
		if err != nil || tx == nil {
			return after, err
		}
		return after, withServerRole(tx, func() error { return markApplied(ctx, tx, d, call.Key) })
	}
	if err := checkActionRequire(a, id); err != nil {
		return false, err
	}
	var res *Result
	if a.Kind == "transaction" {
		res, err = s.execTransaction(ctx, rt, a, call.Args, id, emit, "")
	} else {
		res, err = s.execAction(ctx, rt, a, call.Args, id, emit, rt.AppID)
	}
	switch {
	case alreadyApplied(err):
		return true, markApplied(ctx, s.DB, d, call.Key)
	case err != nil:
		return false, err
	case a.Kind == "call_webhook":
		if res.Status >= 400 {
			return false, fmt.Errorf("webhook answered %d", res.Status)
		}
		// The webhook was sent: record it even if the server is now stopping.
		mark, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return false, markApplied(mark, s.DB, d, call.Key)
	}
	return false, nil
}

// alreadyApplied reports a consumer assertion that says the effect exists.
func alreadyApplied(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	m, _ := e.Detail.(map[string]any)
	return m["code"] == "DUPLICATE" || m["code"] == "ALREADY_APPLIED"
}

// markApplied records a finished call, only while this attempt holds the lease.
func markApplied(ctx context.Context, q cluster.Execer, d *delivery, key string) error {
	tag, err := q.Exec(ctx, `update flutics.event_deliveries set applied = array_append(applied, $3), updated_at = now()
		where id = $1 and status = 'running' and attempts = $2 and not ($3 = any(applied))`, d.ID, d.Attempts, key)
	if err == nil && tag.RowsAffected() != 1 {
		err = errors.New("delivery lease lost")
	}
	return err
}

// observeDeliveries publishes the backlog gauges and warns when it is stuck.
func (s *Service) observeDeliveries(ctx context.Context) error {
	var oldest float64
	var dead int
	err := s.eachOrg(ctx, func(ctx context.Context) error {
		var age float64
		var n int
		if err := s.DB.QueryRow(ctx, `select
				coalesce(extract(epoch from now() - min(d.created_at) filter (where d.status <> 'dead')), 0)::float8,
				count(*) filter (where d.status = 'dead')
			from flutics.event_deliveries d join flutics.event_subscriptions s on s.id = d.subscription_id and s.enabled and s.active
			where d.status in ('pending','running','retrying','dead')`).Scan(&age, &n); err != nil {
			return err
		}
		oldest, dead = max(oldest, age), dead+n
		return nil
	})
	if err != nil {
		return err
	}
	metrics.EventDeliveryOldestPending.Set(oldest)
	metrics.EventDeliveriesDead.Set(float64(dead))
	if oldest > deliveryLease.Seconds() {
		slog.Warn("event deliveries are backing up", "oldest_pending_seconds", int(oldest), "dead", dead)
	}
	return nil
}
