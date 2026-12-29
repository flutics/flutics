package core

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

const (
	// maxEventsPerEmit bounds one emit statement.
	maxEventsPerEmit = 1000
	// maxEventDepth stops apps that keep triggering each other.
	maxEventDepth = 16
)

// eventDepthKey carries how many events led to the running action.
type eventDepthKey struct{}

func eventDepth(ctx context.Context) int {
	n, _ := ctx.Value(eventDepthKey{}).(int)
	return n
}

// emittedRow keeps data as the bytes Postgres produced, so large integers and
// numerics are not rounded through float64.
type emittedRow struct {
	Subject       *string         `json:"subject"`
	CorrelationID *string         `json:"correlation_id"`
	DedupeKey     *string         `json:"dedupe_key"`
	Data          json.RawMessage `json:"data"`
}

// writeEvents runs the action's emits in tx: the select under the app role (so
// RLS applies), the outbox insert under the server role. Any failure aborts the
// action, so a change and its events commit together or not at all.
func (s *Service) writeEvents(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, binds map[string]string) error {
	depth := eventDepth(ctx)
	for _, ce := range rt.C.Emits[a.ID] {
		raws, err := emitRows(ctx, tx, ce, binds, s.Cfg.MaxResultBytes)
		if err != nil {
			return err
		}
		if len(raws) > 0 && depth > maxEventDepth {
			return errf(422, "emit %s: event chain is deeper than %d", ce.Emit.Type, maxEventDepth)
		}
		for _, raw := range raws {
			var row emittedRow
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &row) != nil || json.Unmarshal(row.Data, &fields) != nil || fields == nil {
				return errf(500, "emit %s: rows need text subject/correlation_id and a json object data", ce.Emit.Type)
			}
			if len(ce.Schema) > 0 {
				if err := manifest.ValidateEventPayload(ce.Emit.Type, ce.Schema, fields); err != nil {
					return errf(422, "%s", err.Error())
				}
			} else {
				for _, k := range ce.Emit.Required {
					if v, ok := fields[k]; !ok || string(v) == "null" {
						return errf(422, "emit %s: data.%s is required", ce.Emit.Type, k)
					}
				}
			}
			if err := s.withServerRole(ctx, tx, rt, func() error {
				return insertEvent(ctx, tx, rt, ce.Emit.Type, row, depth, "")
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// emitRows reads one emit's rows, failing as soon as they pass maxBytes in total.
func emitRows(ctx context.Context, tx pgx.Tx, ce *manifest.CompiledEmit, binds map[string]string, maxBytes int) ([][]byte, error) {
	params := []any{}
	for _, name := range ce.Params {
		if v, ok := binds[name]; ok {
			params = append(params, v)
		} else {
			params = append(params, nil)
		}
	}
	// An oversized row comes back null, so it is never loaded into the server.
	rows, err := tx.Query(ctx, fmt.Sprintf("select case when octet_length(j::text) <= %d then j end from (select to_jsonb(e) as j from (%s\n) e limit %d) r",
		maxBytes, ce.SQL, maxEventsPerEmit+1), params...)
	if err != nil {
		return nil, mapPgErr(err)
	}
	defer rows.Close()
	out, size := [][]byte{}, 0
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, mapPgErr(err)
		}
		if size += len(raw); raw == nil || size > maxBytes {
			return nil, errf(500, "emit %s: data is too large", ce.Emit.Type)
		}
		if out = append(out, raw); len(out) > maxEventsPerEmit {
			return nil, errf(500, "emit %s returned more than %d events", ce.Emit.Type, maxEventsPerEmit)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgErr(err)
	}
	return out, nil
}

// insertEvent writes the outbox row and one delivery per active subscription in
// the same statement. Paused subscriptions get a row too: it waits for resume.
// A repeated dedupe_key writes nothing.
func insertEvent(ctx context.Context, tx pgx.Tx, rt *appRuntime, typ string, row emittedRow, depth int, actorID string) error {
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	// seq is taken at insert but visible at commit: a publisher's ordered events
	// hold its lock until commit, so delivery order matches commit order. One
	// lock per app, because a lock per correlation id can deadlock.
	// shortcut: one app's emitting transactions queue; lock per correlation id in
	// sorted order if that limits throughput.
	if str(row.CorrelationID) != "" {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, rt.AppID); err != nil {
			return mapPgErr(err)
		}
	}
	if _, err := tx.Exec(ctx, `with ev as (
			insert into flutics.app_events(org_id, workspace_id, publisher_app_id, publisher, type, subject, correlation_id, data, dedupe_key, depth, actor_id)
			values ((select w.org_id from flutics.workspaces w where w.id = $1), $1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			on conflict (publisher_app_id, type, dedupe_key) where dedupe_key is not null do nothing
			returning *)
		insert into flutics.event_deliveries(org_id, workspace_id, event_id, subscription_id, consumer_app_id, correlation_id, seq)
		select ev.org_id, ev.workspace_id, ev.id, s.id, s.consumer_app_id, ev.correlation_id, ev.seq
		from ev join flutics.event_subscriptions s on s.workspace_id = ev.workspace_id and s.event_type = ev.type and s.active`,
		rt.WorkspaceID, rt.AppID, rt.Slug, typ, str(row.Subject), str(row.CorrelationID), []byte(row.Data), row.DedupeKey, depth, nullable(actorID)); err != nil {
		return err
	}
	return cluster.Notify(ctx, tx, cluster.ChanDeliveries, "")
}
