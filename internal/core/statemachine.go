package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func (s *Service) runTransition(ctx context.Context, tx pgx.Tx, rt *appRuntime, mu *manifest.Mutation, binds map[string]string, id *Identity) (int, error) {
	sm := rt.C.StateMachines[mu.Machine]
	if sm == nil {
		return 0, errf(500, "state machine %q is not compiled", mu.Machine)
	}
	rowKey := mu.Row
	if rowKey == "" {
		rowKey = "id"
	}
	rowID, ok := binds[rowKey]
	if !ok {
		return 0, errf(400, "bind :%s is required for transition", rowKey)
	}
	t := rt.M.Table(sm.Machine.Table)
	if t == nil {
		return 0, errf(500, "table %s missing", sm.Machine.Table)
	}
	// A transition reads the row and updates it in place, so it is a write path and
	// must honour the table's allow_external / allow_anonymous flags like any other
	// mutation (MDW-122).
	if err := CheckTableAccess(id, t); err != nil {
		return 0, err
	}
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(t.Name)
	F := manifest.QuoteIdent(sm.Machine.Field)
	hasVersion := t.Column("version") != nil
	sql := fmt.Sprintf("select %s from %s where id = ($1::text)::uuid for update", F, T)
	var from string
	if err := tx.QueryRow(ctx, sql, rowID).Scan(&from); err != nil {
		if noRows(err) {
			return 0, s.refuseMissingRowID(ctx, tx, rt, sm.Machine.Table, rowID)
		}
		return 0, mapPgErr(err)
	}
	evs := sm.Machine.Transitions[from]
	if evs == nil {
		return 0, &Error{Status: 422, Msg: fmt.Sprintf("state %q allows no transitions", from), Detail: map[string]any{"code": "INVALID_STATE", "state": from}}
	}
	event := mu.Event
	if strings.HasPrefix(event, ":") {
		name := strings.TrimPrefix(event, ":")
		if b, ok := binds[name]; ok {
			event = b
		} else {
			return 0, errf(400, "unknown transition event bind :%s", name)
		}
	}
	to, ok := evs[event]
	if !ok {
		return 0, &Error{Status: 422, Msg: fmt.Sprintf("transition %q is not allowed from %q", event, from), Detail: map[string]any{"code": "INVALID_TRANSITION", "event": event, "state": from}}
	}
	set := fmt.Sprintf("%s = ($2::text)::%s", F, manifest.ArgPGType("enum"))
	params := []any{rowID, to}
	if hasVersion {
		set += ", version = version + 1"
	}
	up := fmt.Sprintf("update %s set %s where id = ($1::text)::uuid returning id", T, set)
	tag, err := tx.Exec(ctx, up, params...)
	if err != nil {
		return 0, mapPgErr(err)
	}
	if tag.RowsAffected() == 0 {
		return 0, s.refuseMissingRowID(ctx, tx, rt, sm.Machine.Table, rowID)
	}
	// Transition audit event in the same transaction.
	typ := sm.Machine.ID + "." + event
	payload := map[string]any{"row_id": rowID, "from": from, "to": to}
	actor := events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"}
	if err := s.withServerRole(ctx, tx, rt, func() error {
		_, err := s.Bus.PublishTx(ctx, tx, events.Event{
			WorkspaceID: rt.WorkspaceID, AppID: rt.AppID, App: rt.Slug, Type: typ, Actor: actor,
			Payload: json.RawMessage(mustJSON(payload)),
		})
		return err
	}); err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
