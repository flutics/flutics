package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/flutics/meadow/internal/auth"
	"github.com/flutics/meadow/internal/events"
	"github.com/flutics/meadow/internal/manifest"
	"github.com/flutics/meadow/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// InitEvents creates the bus on q and registers the platform consumers:
// the Event Persister, the automation worker and the webhook subscriber.
func (s *Service) InitEvents(q events.Queue) *events.Bus {
	b := events.NewBus(q)
	b.Register("persister", s.persistEvent)
	b.Register("automations", s.handleAutomations)
	b.Register("webhooks", s.handleWebhooks)
	s.Bus = b
	return b
}

// RetryBackoff is the delay before automation/webhook retry n (1-based). Tests shorten it.
var RetryBackoff = func(n int) time.Duration {
	d := time.Duration(1<<min(n-1, 5)) * 500 * time.Millisecond
	return min(d, 15*time.Second)
}

func nullUUID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// persistEvent is the Event Persister: every event lands in meadow.events (idempotent by id).
func (s *Service) persistEvent(ctx context.Context, ev events.Event, _ int) error {
	actor := ev.Actor.Email
	if actor == "" {
		actor = ev.Actor.Kind
	}
	_, err := s.DB.Exec(ctx, `insert into meadow.events(id, workspace_id, app_id, app, type, payload, actor_id, actor, depth, causation_id, created_at)
		values ($1, (select id from meadow.workspaces where id = $2::uuid), (select id from meadow.apps where id = $3::uuid), $4, $5, $6, $7, $8, $9, $10, $11)
		on conflict (id) do nothing`,
		ev.ID, ev.WorkspaceID, nullUUID(ev.AppID), ev.App, ev.Type, []byte(ev.Payload), nullUUID(ev.Actor.ID), actor, ev.Depth, nullUUID(ev.CausationID), ev.CreatedAt)
	return err
}

// eventVisible reports whether subscriber may react to an event emitted by emitter.
func eventVisible(emitter, sub *appRuntime, typ string) bool {
	if emitter == nil {
		return false
	}
	if emitter.AppID == sub.AppID {
		return true
	}
	if strings.HasPrefix(typ, "record.") {
		return false
	}
	d := emitter.M.Event(typ)
	if d == nil {
		return false
	}
	switch d.Visibility {
	case manifest.Public:
		return emitter.WorkspaceID == sub.WorkspaceID
	case manifest.Protected:
		for _, t := range d.ShareWith {
			if t == "app:"+sub.Slug || t == "workspace:"+sub.WorkspaceSlug {
				return true
			}
		}
	}
	return false
}

// handleAutomations finds every automation subscribed to the event and runs it.
func (s *Service) handleAutomations(ctx context.Context, ev events.Event, _ int) error {
	if ev.AppID == "" || strings.HasPrefix(ev.Type, "app.") {
		return nil
	}
	emitter, err := s.runtimeFor(ctx, ev.AppID)
	if err != nil {
		if err == ErrNotFound {
			return nil
		}
		return err
	}
	rows, err := s.DB.Query(ctx, `select id from meadow.apps where kind = 'app' and current_version_id is not null and workspace_id = $1`, ev.WorkspaceID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	var errs []error
	for _, appID := range ids {
		rt, err := s.runtimeFor(ctx, appID)
		if err != nil {
			continue
		}
		for _, au := range rt.M.Automations {
			if au.On != ev.Type || (au.From != "" && au.From != ev.App) || !eventVisible(emitter, rt, ev.Type) {
				continue
			}
			if err := s.runAutomation(ctx, rt, au, ev, false); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// permanent reports errors that retrying cannot fix (validation, grants, RLS).
func permanent(err error) bool {
	if e, ok := AsError(err); ok {
		return e.Status >= 400 && e.Status < 500 && e.Status != 429 && e.Status != 408
	}
	return false
}

// runAutomation executes one automation for one event with retries; exhausted
// or permanently failing runs are recorded as dead letters. It returns an error
// only when the run could not be recorded (so the queue redelivers).
func (s *Service) runAutomation(ctx context.Context, rt *appRuntime, au *manifest.Automation, ev events.Event, force bool) error {
	target := au.Run.Action
	if au.Run.App != "" && au.Run.App != rt.Slug {
		target = au.Run.App + "." + au.Run.Action
	}
	var runID, status string
	var attempts int
	err := s.DB.QueryRow(ctx, `insert into meadow.automation_runs(event_id, workspace_id, app_id, automation, target) values ($1,$2,$3,$4,$5)
		on conflict (event_id, app_id, automation) do update set target = excluded.target
		returning id, status, attempts`, ev.ID, ev.WorkspaceID, rt.AppID, au.ID, target).Scan(&runID, &status, &attempts)
	if err != nil {
		return err
	}
	if !force && (status == "succeeded" || status == "dead" || status == "skipped") {
		return nil
	}
	if force {
		attempts = 0
	}
	finish := func(st string, errMsg *string, result any) error {
		var rj []byte
		if result != nil {
			rj, _ = json.Marshal(result)
		}
		_, err := s.DB.Exec(context.WithoutCancel(ctx), `update meadow.automation_runs set status = $2, attempts = $3, last_error = $4, result = $5, finished_at = now() where id = $1`,
			runID, st, attempts, errMsg, rj)
		if st == "dead" {
			s.Audit(ctx, rt.WorkspaceID, ev.Actor.ID, ev.Actor.Email, "automation.dead", rt.Slug+"."+au.ID, map[string]any{"event": ev.ID, "error": deref(errMsg)})
		}
		return err
	}
	fail := func(msg string) error { return finish("dead", &msg, nil) }
	if ev.Depth >= events.MaxDepth {
		msg := fmt.Sprintf("automation chain depth limit (%d) reached", events.MaxDepth)
		return finish("skipped", &msg, nil)
	}
	if ev.Actor.ID == "" {
		return fail("the event has no user actor to run as")
	}
	perms, err := rbac.Effective(ctx, s.DB, ev.Actor.ID, rt.WorkspaceID)
	if err != nil {
		return err
	}
	if !perms.Has(rbac.AppsExecute) {
		return fail(fmt.Sprintf("%s cannot run actions in this workspace (missing %s)", orDefault(ev.Actor.Email, ev.Actor.ID), rbac.AppsExecute))
	}
	id, err := s.LoadIdentity(ctx, ev.Actor.ID, rt.WorkspaceID)
	if err != nil {
		return fail("actor not found")
	}
	var payload any
	json.Unmarshal(ev.Payload, &payload)
	tctx := map[string]any{
		"event":   map[string]any{"id": ev.ID, "type": ev.Type, "app": ev.App, "workspace_id": ev.WorkspaceID, "created_at": ev.CreatedAt.Format(time.RFC3339)},
		"payload": payload,
		"actor":   map[string]any{"id": ev.Actor.ID, "email": ev.Actor.Email},
	}
	args := manifest.RenderArgs(au.Run.Args, tctx)
	cctx := WithCause(ctx, Cause{EventID: ev.ID, Depth: ev.Depth, Automation: rt.Slug + "." + au.ID})
	max := 1 + au.RetryCount()
	var lastErr string
	for attempts < max {
		attempts++
		res, err := s.RunAction(cctx, rt.AppID, target, args, id)
		if err == nil {
			return finish("succeeded", nil, map[string]any{"rows": res.RowCount, "emitted": res.Emitted})
		}
		lastErr = err.Error()
		s.DB.Exec(ctx, `update meadow.automation_runs set status = 'failed', attempts = $2, last_error = $3 where id = $1`, runID, attempts, lastErr)
		if permanent(err) || attempts >= max {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(RetryBackoff(attempts)):
		}
	}
	return fail(lastErr)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---- outbound webhooks ----

// Subscription is an outbound webhook subscription.
type Subscription struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	URL        string    `json:"url"`
	Types      []string  `json:"types"`
	Enabled    bool      `json:"enabled"`
	SecretHint string    `json:"secret_hint"`
	CreatedAt  time.Time `json:"created_at"`
	Delivered  int       `json:"delivered"`
	Dead       int       `json:"dead"`
	LastStatus *int      `json:"last_status,omitempty"`
}

func (s *Service) handleWebhooks(ctx context.Context, ev events.Event, _ int) error {
	rows, err := s.DB.Query(ctx, `select id, url, types, secret_enc from meadow.event_subscriptions where workspace_id = $1 and enabled`, ev.WorkspaceID)
	if err != nil {
		return err
	}
	type sub struct {
		id, url string
		secret  []byte
	}
	subs := []sub{}
	for rows.Next() {
		var x sub
		var types []string
		if err := rows.Scan(&x.id, &x.url, &types, &x.secret); err != nil {
			rows.Close()
			return err
		}
		for _, t := range types {
			if events.Match(t, ev.Type) {
				subs = append(subs, x)
				break
			}
		}
	}
	rows.Close()
	if len(subs) == 0 {
		return nil
	}
	body, err := json.Marshal(webhookBody(ev))
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	errs := make([]error, len(subs))
	for i, x := range subs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			secret, err := auth.Decrypt(s.Cfg.Secret, x.secret)
			if err != nil {
				errs[i] = err
				return
			}
			errs[i] = s.deliver(ctx, x.id, x.url, string(secret), ev, body)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func webhookBody(ev events.Event) map[string]any {
	return map[string]any{"id": ev.ID, "type": ev.Type, "workspace_id": ev.WorkspaceID, "app": ev.App, "app_id": ev.AppID,
		"actor": ev.Actor, "created_at": ev.CreatedAt, "payload": ev.Payload, "depth": ev.Depth}
}

// WebhookAttempts is the number of delivery attempts per subscription and event.
var WebhookAttempts = 6

func (s *Service) deliver(ctx context.Context, subID, target, secret string, ev events.Event, body []byte) error {
	var delID, status string
	var attempts int
	if err := s.DB.QueryRow(ctx, `insert into meadow.event_deliveries(subscription_id, event_id, workspace_id) values ($1,$2,$3)
		on conflict (subscription_id, event_id) do update set workspace_id = excluded.workspace_id returning id, status, attempts`,
		subID, ev.ID, ev.WorkspaceID).Scan(&delID, &status, &attempts); err != nil {
		return err
	}
	if status != "pending" {
		return nil
	}
	client := s.egressClient()
	for attempts < WebhookAttempts {
		attempts++
		code, err := s.post(ctx, client, target, secret, ev, body, attempts)
		var msg *string
		if err != nil {
			m := err.Error()
			msg = &m
		} else if code < 200 || code > 299 {
			m := fmt.Sprintf("HTTP %d", code)
			msg = &m
		}
		var codeP *int
		if code > 0 {
			codeP = &code
		}
		if msg == nil {
			_, err := s.DB.Exec(ctx, `update meadow.event_deliveries set status = 'delivered', attempts = $2, response_status = $3, last_error = null, delivered_at = now() where id = $1`, delID, attempts, codeP)
			return err
		}
		retryable := err != nil || code >= 500 || code == 408 || code == 429
		final := !retryable || attempts >= WebhookAttempts
		st := "pending"
		if final {
			st = "dead"
		}
		s.DB.Exec(ctx, `update meadow.event_deliveries set status = $2, attempts = $3, response_status = $4, last_error = $5 where id = $1`, delID, st, attempts, codeP, msg)
		if final {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(RetryBackoff(attempts)):
		}
	}
	return nil
}

func (s *Service) post(ctx context.Context, client *http.Client, target, secret string, ev events.Event, body []byte, attempt int) (int, error) {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Meadow-Events/1")
	req.Header.Set("Meadow-Event-Id", ev.ID)
	req.Header.Set("Meadow-Event-Type", ev.Type)
	req.Header.Set("Meadow-Delivery-Attempt", fmt.Sprint(attempt))
	req.Header.Set(events.SignatureHeader, events.Sign(secret, time.Now().Unix(), body))
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (s *Service) allowlisted(host string) bool {
	for _, h := range s.Cfg.WebhookAllow {
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

// egressClient refuses link-local/metadata addresses always, and loopback or
// private addresses unless the host is in MEADOW_WEBHOOK_ALLOWLIST.
func (s *Service) egressClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, _ := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		if ip == nil {
			return nil
		}
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("refusing to connect to %s", ip)
		}
		return nil
	}}
	tr := &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if !s.allowlisted(host) {
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				for _, ip := range ips {
					if ip.IP.IsLoopback() || ip.IP.IsPrivate() {
						return nil, fmt.Errorf("%s resolves to a private address; add it to MEADOW_WEBHOOK_ALLOWLIST", host)
					}
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(host, port))
		}}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (s *Service) checkSubscriptionURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errf(400, "url must be an http(s) URL")
	}
	if u.Scheme == "http" && !s.allowlisted(u.Hostname()) {
		return "", errf(400, "plain http is only allowed for hosts in MEADOW_WEBHOOK_ALLOWLIST")
	}
	if u.User != nil {
		return "", errf(400, "credentials in the URL are not allowed; verify the signature instead")
	}
	return u.String(), nil
}

func cleanTypes(types []string) ([]string, error) {
	out := []string{}
	for _, t := range types {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if t != "*" && !strings.HasSuffix(t, ".*") && strings.ContainsAny(t, "* ") {
			return nil, errf(400, "event type patterns are *, an exact type, or a prefix like deal.*")
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		out = []string{"*"}
	}
	return out, nil
}

// CreateSubscription stores a webhook subscription and returns its signing secret (shown once).
func (s *Service) CreateSubscription(ctx context.Context, wsID, userID, name, target string, types []string) (*Subscription, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return nil, "", errf(400, "name is required")
	}
	u, err := s.checkSubscriptionURL(target)
	if err != nil {
		return nil, "", err
	}
	if types, err = cleanTypes(types); err != nil {
		return nil, "", err
	}
	secret := auth.NewToken("whsec_")
	enc, err := auth.Encrypt(s.Cfg.Secret, []byte(secret))
	if err != nil {
		return nil, "", err
	}
	sub := &Subscription{Name: name, URL: u, Types: types, Enabled: true, SecretHint: secret[len(secret)-4:]}
	err = s.DB.QueryRow(ctx, `insert into meadow.event_subscriptions(workspace_id, name, url, types, secret_enc, secret_hint, created_by)
		values ($1,$2,$3,$4,$5,$6,$7) returning id, created_at`, wsID, name, u, types, enc, sub.SecretHint, nullable(userID)).Scan(&sub.ID, &sub.CreatedAt)
	if err != nil {
		return nil, "", err
	}
	s.Audit(ctx, wsID, userID, "", "subscription.create", name, map[string]any{"url": u, "types": types})
	return sub, secret, nil
}

// UpdateSubscription changes name, url, types or enabled; rotate returns a new secret.
func (s *Service) UpdateSubscription(ctx context.Context, wsID, id string, name, target *string, types []string, enabled *bool, rotate bool) (string, error) {
	tag, err := s.DB.Exec(ctx, `select 1 from meadow.event_subscriptions where id = $1 and workspace_id = $2`, id, wsID)
	if err != nil || tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return "", errf(400, "name is required")
		}
		s.DB.Exec(ctx, `update meadow.event_subscriptions set name = $2 where id = $1`, id, strings.TrimSpace(*name))
	}
	if target != nil {
		u, err := s.checkSubscriptionURL(*target)
		if err != nil {
			return "", err
		}
		s.DB.Exec(ctx, `update meadow.event_subscriptions set url = $2 where id = $1`, id, u)
	}
	if types != nil {
		t, err := cleanTypes(types)
		if err != nil {
			return "", err
		}
		s.DB.Exec(ctx, `update meadow.event_subscriptions set types = $2 where id = $1`, id, t)
	}
	if enabled != nil {
		s.DB.Exec(ctx, `update meadow.event_subscriptions set enabled = $2 where id = $1`, id, *enabled)
	}
	if rotate {
		secret := auth.NewToken("whsec_")
		enc, err := auth.Encrypt(s.Cfg.Secret, []byte(secret))
		if err != nil {
			return "", err
		}
		s.DB.Exec(ctx, `update meadow.event_subscriptions set secret_enc = $2, secret_hint = $3 where id = $1`, id, enc, secret[len(secret)-4:])
		return secret, nil
	}
	return "", nil
}

func (s *Service) DeleteSubscription(ctx context.Context, wsID, id string) error {
	tag, err := s.DB.Exec(ctx, `delete from meadow.event_subscriptions where id = $1 and workspace_id = $2`, id, wsID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) ListSubscriptions(ctx context.Context, wsID string) ([]*Subscription, error) {
	rows, err := s.DB.Query(ctx, `select s.id, s.name, s.url, s.types, s.enabled, s.secret_hint, s.created_at,
		(select count(*) from meadow.event_deliveries d where d.subscription_id = s.id and d.status = 'delivered'),
		(select count(*) from meadow.event_deliveries d where d.subscription_id = s.id and d.status = 'dead'),
		(select d.response_status from meadow.event_deliveries d where d.subscription_id = s.id order by d.created_at desc limit 1)
		from meadow.event_subscriptions s where s.workspace_id = $1 order by s.created_at`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Subscription{}
	for rows.Next() {
		x := &Subscription{}
		if err := rows.Scan(&x.ID, &x.Name, &x.URL, &x.Types, &x.Enabled, &x.SecretHint, &x.CreatedAt, &x.Delivered, &x.Dead, &x.LastStatus); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- event log ----

// EventRow is a persisted event.
type EventRow struct {
	ID          string          `json:"id"`
	App         string          `json:"app"`
	AppName     string          `json:"app_name,omitempty"`
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"payload"`
	Actor       string          `json:"actor"`
	Depth       int             `json:"depth"`
	CausationID *string         `json:"causation_id,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	Runs        int             `json:"runs"`
	Failed      int             `json:"failed"`
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	Type, App, Q string
	Before       *time.Time
	Limit        int
}

const eventCols = `e.id, e.app, coalesce(a.name, ''), e.type, e.payload, e.actor, e.depth, e.causation_id::text, e.created_at,
	(select count(*) from meadow.automation_runs r where r.event_id = e.id),
	(select count(*) from meadow.automation_runs r where r.event_id = e.id and r.status = 'dead') +
	(select count(*) from meadow.event_deliveries d where d.event_id = e.id and d.status = 'dead')`

func scanEvents(rows pgx.Rows) ([]*EventRow, error) {
	defer rows.Close()
	out := []*EventRow{}
	for rows.Next() {
		e := &EventRow{}
		var p []byte
		if err := rows.Scan(&e.ID, &e.App, &e.AppName, &e.Type, &p, &e.Actor, &e.Depth, &e.CausationID, &e.CreatedAt, &e.Runs, &e.Failed); err != nil {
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
		add("(e.payload::text ilike '%%' || $%d || '%%' or e.actor ilike '%%' || $%[1]d || '%%' or e.id::text = $%[1]d)", f.Q)
	}
	if f.Before != nil {
		add("e.created_at < $%d", *f.Before)
	}
	args = append(args, f.Limit)
	rows, err := s.DB.Query(ctx, `select `+eventCols+` from meadow.events e left join meadow.apps a on a.id = e.app_id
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
		"types": `select distinct type from meadow.events where workspace_id = $1 order by 1`,
		"apps":  `select distinct app from meadow.events where workspace_id = $1 and app <> '' order by 1`,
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

// AutomationRun is one automation execution (dead = dead letter).
type AutomationRun struct {
	ID         string          `json:"id"`
	EventID    string          `json:"event_id"`
	EventType  string          `json:"event_type"`
	App        string          `json:"app"`
	AppName    string          `json:"app_name"`
	Automation string          `json:"automation"`
	Target     string          `json:"target"`
	Status     string          `json:"status"`
	Attempts   int             `json:"attempts"`
	LastError  *string         `json:"last_error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
}

// Delivery is one webhook delivery record.
type Delivery struct {
	ID             string     `json:"id"`
	EventID        string     `json:"event_id"`
	EventType      string     `json:"event_type"`
	Subscription   string     `json:"subscription"`
	Status         string     `json:"status"`
	Attempts       int        `json:"attempts"`
	ResponseStatus *int       `json:"response_status,omitempty"`
	LastError      *string    `json:"last_error,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
}

func (s *Service) listRuns(ctx context.Context, where string, args ...any) ([]*AutomationRun, error) {
	rows, err := s.DB.Query(ctx, `select r.id, r.event_id, coalesce(e.type, ''), a.slug, a.name, r.automation, r.target, r.status, r.attempts, r.last_error, r.result, r.started_at, r.finished_at
		from meadow.automation_runs r join meadow.apps a on a.id = r.app_id left join meadow.events e on e.id = r.event_id
		where `+where+` order by r.started_at desc limit 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AutomationRun{}
	for rows.Next() {
		r := &AutomationRun{}
		var res []byte
		if err := rows.Scan(&r.ID, &r.EventID, &r.EventType, &r.App, &r.AppName, &r.Automation, &r.Target, &r.Status, &r.Attempts, &r.LastError, &res, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		if res != nil {
			r.Result = res
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) listDeliveries(ctx context.Context, where string, args ...any) ([]*Delivery, error) {
	rows, err := s.DB.Query(ctx, `select d.id, d.event_id, coalesce(e.type, ''), s.name, d.status, d.attempts, d.response_status, d.last_error, d.created_at, d.delivered_at
		from meadow.event_deliveries d join meadow.event_subscriptions s on s.id = d.subscription_id left join meadow.events e on e.id = d.event_id
		where `+where+` order by d.created_at desc limit 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Delivery{}
	for rows.Next() {
		d := &Delivery{}
		if err := rows.Scan(&d.ID, &d.EventID, &d.EventType, &d.Subscription, &d.Status, &d.Attempts, &d.ResponseStatus, &d.LastError, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListAutomationRuns returns runs in a workspace, optionally filtered by status.
func (s *Service) ListAutomationRuns(ctx context.Context, wsID, status string) ([]*AutomationRun, error) {
	if status != "" {
		return s.listRuns(ctx, "r.workspace_id = $1 and r.status = $2", wsID, status)
	}
	return s.listRuns(ctx, "r.workspace_id = $1", wsID)
}

// ListDeliveries returns webhook deliveries in a workspace, optionally by status.
func (s *Service) ListDeliveries(ctx context.Context, wsID, status string) ([]*Delivery, error) {
	if status != "" {
		return s.listDeliveries(ctx, "d.workspace_id = $1 and d.status = $2", wsID, status)
	}
	return s.listDeliveries(ctx, "d.workspace_id = $1", wsID)
}

// GetEvent returns an event with its automation runs and deliveries.
func (s *Service) GetEvent(ctx context.Context, wsID, id string) (map[string]any, error) {
	if !uuidLike(id) {
		return nil, ErrNotFound
	}
	rows, err := s.DB.Query(ctx, `select `+eventCols+` from meadow.events e left join meadow.apps a on a.id = e.app_id where e.workspace_id = $1 and e.id = $2`, wsID, id)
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
	runs, err := s.listRuns(ctx, "r.event_id = $1", id)
	if err != nil {
		return nil, err
	}
	dels, err := s.listDeliveries(ctx, "d.event_id = $1", id)
	if err != nil {
		return nil, err
	}
	caused, err := s.ListEvents(ctx, wsID, EventFilter{Limit: 50})
	if err != nil {
		return nil, err
	}
	children := []*EventRow{}
	for _, c := range caused {
		if c.CausationID != nil && *c.CausationID == id {
			children = append(children, c)
		}
	}
	return map[string]any{"event": evs[0], "runs": runs, "deliveries": dels, "caused": children}, nil
}

// RetryAutomationRun re-runs a failed or dead automation for its event.
func (s *Service) RetryAutomationRun(ctx context.Context, wsID, runID string) error {
	var appID, automation, eventID string
	if err := s.DB.QueryRow(ctx, `select app_id, automation, event_id from meadow.automation_runs where id = $1 and workspace_id = $2`, runID, wsID).
		Scan(&appID, &automation, &eventID); err != nil {
		return ErrNotFound
	}
	var ev events.Event
	var p []byte
	var actorID, appIDEv, causation *string
	if err := s.DB.QueryRow(ctx, `select id, workspace_id, coalesce(app_id::text, ''), app, type, payload, actor_id::text, actor, depth, causation_id::text, created_at from meadow.events where id = $1`, eventID).
		Scan(&ev.ID, &ev.WorkspaceID, &appIDEv, &ev.App, &ev.Type, &p, &actorID, &ev.Actor.Email, &ev.Depth, &causation, &ev.CreatedAt); err != nil {
		return errf(409, "the event is no longer stored")
	}
	ev.Payload, ev.AppID, ev.Actor.ID = p, deref(appIDEv), deref(actorID)
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	for _, au := range rt.M.Automations {
		if au.ID == automation {
			return s.runAutomation(ctx, rt, au, ev, true)
		}
	}
	return errf(409, "automation %s is no longer in %s's manifest", automation, rt.Slug)
}
