package core

import (
	"context"
	"encoding/json"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
)

// A queued action is an app event the app sends to itself. Manifests cannot
// declare or subscribe to this type: event type names have no colon.
const queuePrefix = "queue:"

const (
	queueSendRate    = "60/min" // per user and app
	maxQueueArgs     = 16 << 10
	maxQueueDedupKey = 200
)

func queueType(appID, actionID string) string { return queuePrefix + appID + ":" + actionID }

// queueIdentity returns the identity a queued action runs as, if the user may
// run it now. It is checked at send and again at every delivery.
func (s *Service) queueIdentity(ctx context.Context, rt *appRuntime, a *manifest.Action, userID string) (*Identity, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Status != "active" || u.Kind == "external" {
		return nil, errf(403, "this user cannot run queued actions")
	}
	perms, err := rbac.Effective(ctx, s.DB, u.ID, rt.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if !perms.Has(rbac.AppsExecute) {
		if !s.UserShareCanExecuteOnApp(ctx, u.ID, rt.AppID) {
			return nil, errf(403, "missing permission %s", rbac.AppsExecute)
		}
		if !a.AllowShared {
			return nil, errf(403, "action %q does not allow shared access", a.ID)
		}
	}
	id, err := s.LoadIdentityForUser(ctx, u, rt.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if a.Require != "" && !identityHasGroup(id, a.Require) {
		return nil, errf(403, "missing required group %s", a.Require)
	}
	return id, nil
}

// Enqueue stores a queued action in the outbox. It returns once stored; the
// dispatcher runs it as userID. A repeated dedupeKey of the same user and
// action stores nothing, for as long as the first event is retained.
func (s *Service) Enqueue(ctx context.Context, appID, actionID string, args map[string]any, userID, dedupeKey string) error {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	a := rt.M.Action(actionID)
	if a == nil || !a.Queue {
		return errf(404, "%s does not queue an action named %q", rt.Slug, actionID)
	}
	id, err := s.queueIdentity(ctx, rt, a, userID)
	if err != nil {
		return err
	}
	if err := s.rateLimit(ctx, "queue:"+userID+":"+appID, queueSendRate); err != nil {
		return err
	}
	if err := s.rateLimit(ctx, "a:"+runtimeRateKey(ctx, id, appID, actionID), a.RateLimit); err != nil {
		return err
	}
	if err := s.enforceActionQuota(ctx, rt, userID); err != nil {
		return err
	}
	if err := checkQueueArgs(a, args); err != nil {
		return err
	}
	if args == nil {
		args = map[string]any{}
	}
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if len(data) > maxQueueArgs {
		return errf(400, "queued arguments are limited to %d bytes", maxQueueArgs)
	}
	row := emittedRow{Data: data}
	if len(dedupeKey) > maxQueueDedupKey {
		return errf(400, "dedupe_key is limited to %d bytes", maxQueueDedupKey)
	}
	if dedupeKey != "" {
		// The outbox's unique index has no user column.
		k := userID + ":" + dedupeKey
		row.DedupeKey = &k
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The share lock keeps a publish from removing the queue before the commit.
	typ := queueType(appID, actionID)
	var active bool
	err = tx.QueryRow(ctx, `select true from flutics.event_subscriptions
		where consumer_app_id = $1 and event_type = $2 and active for share`, appID, typ).Scan(&active)
	if noRows(err) {
		return errf(409, "the app no longer queues %q", actionID)
	}
	if err != nil {
		return mapPgErr(err)
	}
	if err := insertEvent(ctx, tx, rt, typ, row, 0, userID); err != nil {
		return mapPgErr(err)
	}
	return tx.Commit(ctx)
}

// checkQueueArgs rejects at send what running the action would reject.
func checkQueueArgs(a *manifest.Action, args map[string]any) error {
	declared, isKey := map[string]bool{}, map[string]bool{}
	for _, ar := range a.Args {
		declared[ar.Name] = true
	}
	for _, k := range a.Key {
		isKey[k] = true
	}
	for k := range args {
		if !declared[k] {
			return errf(400, "unknown argument %q", k)
		}
	}
	for _, ar := range a.Args {
		raw, present := args[ar.Name]
		if !present && a.Kind == "merge_data" && !isKey[ar.Name] {
			continue
		}
		v, err := ar.Coerce(raw)
		if err != nil {
			return &Error{Status: 400, Msg: err.Error()}
		}
		if v == nil && isKey[ar.Name] {
			return errf(400, "key %q is required", ar.Name)
		}
	}
	return nil
}
