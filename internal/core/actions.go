package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/flutics/meadow/internal/events"
	"github.com/flutics/meadow/internal/manifest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// opResult is the outcome of one data action inside a transaction.
type opResult struct {
	res  *Result
	prev []map[string]any // rows before a merge_data update, aligned with res.Rows
	op   string           // inserted | updated | deleted
	tbl  string
}

// pendingEvent is collected inside the transaction and published after commit.
type pendingEvent struct {
	rt      *appRuntime
	typ     string
	payload any
}

func userCtx(id *Identity) map[string]any {
	return map[string]any{"id": id.UserID, "email": id.Email, "name": id.Name}
}

func (s *Service) execAction(ctx context.Context, rt *appRuntime, a *manifest.Action, args map[string]any, id *Identity) (*Result, error) {
	known := map[string]bool{}
	for _, ar := range a.Args {
		known[ar.Name] = true
	}
	for k := range args {
		if !known[k] {
			return nil, errf(400, "unknown argument %q", k)
		}
	}
	if a.Kind == "call_webhook" {
		res, err := s.callWebhook(ctx, rt, a, args, id)
		if err != nil {
			return nil, err
		}
		pending := []pendingEvent{}
		for _, e := range a.Emit {
			tctx := map[string]any{"args": args, "record": res.Rows[0], "user": userCtx(id), "app": map[string]any{"slug": rt.Slug, "name": rt.Name}}
			pending = append(pending, pendingEvent{rt, e.Event, emitPayload(e, tctx, map[string]any{"args": args, "status": res.Status})})
		}
		res.Emitted = s.publishPending(ctx, id, pending)
		return res, nil
	}
	tx, err := s.beginSession(ctx, rt, id, false, "5s")
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var res *Result
	var pending []pendingEvent
	if a.Kind == "composite" {
		res, pending, err = s.runComposite(ctx, tx, rt, a, args, id)
	} else {
		var op *opResult
		op, err = s.runDataOp(ctx, tx, rt, a, args)
		if err == nil {
			res = op.res
			pending = append(recordEvents(rt, op), dataEmits(rt, a, op, args, id)...)
		}
	}
	if err != nil {
		return nil, s.actionErr(rt, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, s.actionErr(rt, err)
	}
	res.Emitted = s.publishPending(ctx, id, pending)
	s.Audit(ctx, rt.WorkspaceID, id.UserID, id.Email, "action.run", rt.Slug+"."+a.ID, map[string]any{"rows": res.RowCount, "events": len(res.Emitted)})
	return res, nil
}

// actionErr maps database errors, using manifest rule messages for check constraints.
func (s *Service) actionErr(rt *appRuntime, err error) error {
	if _, ok := AsError(err); ok {
		return err
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.Hint != "meadow:rule" {
		if msg := rt.M.CheckMessage(pe.ConstraintName); msg != "" {
			return errf(400, "%s", msg)
		}
	}
	return mapPgErr(err)
}

// runDataOp executes an insert_data / merge_data / delete_data action in tx.
func (s *Service) runDataOp(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, args map[string]any) (*opResult, error) {
	for k := range args {
		found := false
		for _, ar := range a.Args {
			if ar.Name == k {
				found = true
			}
		}
		if !found {
			return nil, errf(400, "unknown argument %q", k)
		}
	}
	t := rt.M.Table(a.Table)
	if t == nil {
		return nil, errf(500, "table %s missing", a.Table)
	}
	colType := func(name string) string {
		if name == "id" {
			return "uuid"
		}
		if c := t.Column(name); c != nil {
			pt, _ := manifest.PGType(c.Type)
			return pt
		}
		return "text"
	}
	isKey := map[string]bool{}
	for _, k := range a.Key {
		isKey[k] = true
	}
	type kv struct {
		col string
		val any
	}
	sets, keys := []kv{}, []kv{}
	for _, ar := range a.Args {
		raw, present := args[ar.Name]
		if !present && !isKey[ar.Name] {
			if a.Kind == "merge_data" || (ar.Optional && ar.Default == nil) {
				continue
			}
		}
		if !present && ar.Default == nil && !ar.Optional {
			return nil, errf(400, "argument %q is required", ar.Name)
		}
		v, err := ar.Coerce(raw)
		if err != nil {
			return nil, &Error{Status: 400, Msg: err.Error()}
		}
		var val any
		if v != nil {
			val = *v
		}
		if isKey[ar.Name] {
			if val == nil {
				return nil, errf(400, "key %q is required", ar.Name)
			}
			keys = append(keys, kv{ar.Name, val})
		} else {
			sets = append(sets, kv{ar.Name, val})
		}
	}
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(t.Name)
	params := []any{}
	ph := func(col string, v any) string {
		params = append(params, v)
		return fmt.Sprintf("($%d::text)::%s", len(params), colType(col))
	}
	insertSQL := func() string {
		cols, vals := []string{}, []string{}
		for _, x := range append(append([]kv{}, keys...), sets...) {
			cols = append(cols, manifest.QuoteIdent(x.col))
			vals = append(vals, ph(x.col, x.val))
		}
		if len(cols) == 0 {
			return "insert into " + T + " default values returning *"
		}
		return fmt.Sprintf("insert into %s (%s) values (%s) returning *", T, strings.Join(cols, ", "), strings.Join(vals, ", "))
	}
	where := func() string {
		w := []string{}
		for _, k := range keys {
			w = append(w, manifest.QuoteIdent(k.col)+" = "+ph(k.col, k.val))
		}
		return strings.Join(w, " and ")
	}
	out := &opResult{tbl: t.Name}
	run := func(sql string) (*Result, error) {
		rows, err := tx.Query(ctx, sql, params...)
		if err != nil {
			return nil, err
		}
		return collect(rows, 1000)
	}
	var err error
	switch a.Kind {
	case "insert_data":
		out.op = "inserted"
		out.res, err = run(insertSQL())
	case "merge_data":
		if len(sets) == 0 {
			return nil, errf(400, "nothing to update")
		}
		out.op = "updated"
		// Lock and read the rows first: the previous values feed record.updated
		// payloads and emit `when` conditions.
		prev, perr := run(fmt.Sprintf("select * from %s where %s for update", T, where()))
		if perr != nil {
			return nil, perr
		}
		params = params[:0]
		set := []string{}
		for _, x := range sets {
			set = append(set, manifest.QuoteIdent(x.col)+" = "+ph(x.col, x.val))
		}
		out.res, err = run(fmt.Sprintf("update %s set %s where %s returning *", T, strings.Join(set, ", "), where()))
		if err == nil {
			byID := map[any]map[string]any{}
			for _, r := range prev.Rows {
				byID[r["id"]] = r
			}
			for _, r := range out.res.Rows {
				out.prev = append(out.prev, byID[r["id"]])
			}
		}
		if err == nil && out.res.RowCount == 0 && a.Upsert {
			params = params[:0]
			out.op, out.prev = "inserted", nil
			out.res, err = run(insertSQL())
		}
	case "delete_data":
		out.op = "deleted"
		out.res, err = run(fmt.Sprintf("delete from %s where %s returning *", T, where()))
	default:
		return nil, errf(400, "unsupported action kind %s", a.Kind)
	}
	if err != nil {
		return nil, err
	}
	if out.res.RowCount == 0 && a.Kind != "insert_data" {
		return nil, errf(404, "no matching row, or row-level security does not allow this change")
	}
	return out, nil
}

// runComposite runs each step in the same transaction. Later steps can use
// earlier results through {{ steps.<name>.<column> }}.
func (s *Service) runComposite(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, args map[string]any, id *Identity) (*Result, []pendingEvent, error) {
	argCtx := map[string]any{}
	for _, ar := range a.Args {
		raw, present := args[ar.Name]
		if !present || raw == nil {
			if ar.Default != nil {
				raw = ar.Default
			} else if ar.Optional {
				continue
			} else {
				return nil, nil, errf(400, "argument %q is required", ar.Name)
			}
		}
		if _, err := ar.Coerce(raw); err != nil {
			return nil, nil, &Error{Status: 400, Msg: err.Error()}
		}
		argCtx[ar.Name] = raw
	}
	steps := map[string]any{}
	tctx := map[string]any{"args": argCtx, "steps": steps, "user": userCtx(id), "app": map[string]any{"slug": rt.Slug, "name": rt.Name}}
	pending := []pendingEvent{}
	res := &Result{Columns: []string{}, Rows: []map[string]any{}}
	for _, st := range a.Steps {
		sargs := manifest.RenderArgs(st.Args, tctx)
		if st.Action != "" {
			sa := rt.M.Action(st.Action)
			op, err := s.runDataOp(ctx, tx, rt, sa, sargs)
			if err != nil {
				return nil, nil, stepErr(rt, st.Name, s.actionErr(rt, err))
			}
			pending = append(pending, recordEvents(rt, op)...)
			pending = append(pending, dataEmits(rt, sa, op, sargs, id)...)
			if op.res.RowCount > 0 {
				steps[st.Name] = op.res.Rows[0]
			}
			res = op.res
			continue
		}
		cq := rt.C.Queries[st.Query]
		params, err := bindQueryParams(cq, sargs, id)
		if err != nil {
			return nil, nil, stepErr(rt, st.Name, err)
		}
		rows, err := tx.Query(ctx, cq.SQL, params...)
		if err != nil {
			return nil, nil, stepErr(rt, st.Name, mapPgErr(err))
		}
		qr, err := collect(rows, 1000)
		if err != nil {
			return nil, nil, stepErr(rt, st.Name, mapPgErr(err))
		}
		if qr.RowCount > 0 {
			steps[st.Name] = qr.Rows[0]
		}
	}
	for _, e := range a.Emit {
		pending = append(pending, pendingEvent{rt, e.Event, emitPayload(e, tctx, map[string]any{"args": argCtx, "steps": steps})})
	}
	return res, pending, nil
}

func stepErr(rt *appRuntime, step string, err error) error {
	if e, ok := AsError(err); ok {
		return &Error{Status: e.Status, Msg: "step " + step + ": " + e.Msg}
	}
	return fmt.Errorf("step %s: %w", step, err)
}

func emitPayload(e *manifest.Emit, tctx map[string]any, def map[string]any) any {
	if e.Payload == nil {
		return def
	}
	return manifest.Render(e.Payload, tctx)
}

// recordEvents emits record.inserted / record.updated / record.deleted per row.
func recordEvents(rt *appRuntime, op *opResult) []pendingEvent {
	out := []pendingEvent{}
	for i, row := range op.res.Rows {
		if i >= 100 {
			break
		}
		p := map[string]any{"table": op.tbl, "id": row["id"], "record": row}
		if op.op == "updated" && i < len(op.prev) && op.prev[i] != nil {
			changes := map[string]any{}
			for k, v := range row {
				if k == "updated_at" {
					continue
				}
				if o := op.prev[i][k]; fmt.Sprint(o) != fmt.Sprint(v) {
					changes[k] = map[string]any{"from": o, "to": v}
				}
			}
			p["changes"] = changes
		}
		out = append(out, pendingEvent{rt, "record." + op.op, p})
	}
	return out
}

// dataEmits evaluates an action's emit rules against the rows it wrote.
func dataEmits(rt *appRuntime, a *manifest.Action, op *opResult, args map[string]any, id *Identity) []pendingEvent {
	out := []pendingEvent{}
	for _, e := range a.Emit {
		for i, row := range op.res.Rows {
			if i >= 100 {
				break
			}
			var prev map[string]any
			if i < len(op.prev) {
				prev = op.prev[i]
			}
			if !whenMatches(e.When, row, prev) {
				continue
			}
			tctx := map[string]any{"args": args, "record": row, "previous": prev, "user": userCtx(id), "app": map[string]any{"slug": rt.Slug, "name": rt.Name}}
			out = append(out, pendingEvent{rt, e.Event, emitPayload(e, tctx, map[string]any{"record": row})})
		}
	}
	return out
}

func whenMatches(when map[string]any, row, prev map[string]any) bool {
	if len(when) == 0 {
		return true
	}
	changed := prev == nil
	for k, v := range when {
		if fmt.Sprint(row[k]) != fmt.Sprint(v) {
			return false
		}
		if prev != nil && fmt.Sprint(prev[k]) != fmt.Sprint(row[k]) {
			changed = true
		}
	}
	return changed
}

type causeKey struct{}

// Cause links events emitted by an automation's action to the triggering event.
type Cause struct {
	EventID    string
	Depth      int
	Automation string
}

// WithCause marks ctx as running inside an automation.
func WithCause(ctx context.Context, c Cause) context.Context {
	return context.WithValue(ctx, causeKey{}, c)
}

func causeFrom(ctx context.Context) (Cause, bool) {
	c, ok := ctx.Value(causeKey{}).(Cause)
	return c, ok
}

// publishPending hands committed events to the bus and returns their ids.
func (s *Service) publishPending(ctx context.Context, id *Identity, pending []pendingEvent) []string {
	if s.Bus == nil || len(pending) == 0 {
		return nil
	}
	ids := []string{}
	cause, inAutomation := causeFrom(ctx)
	for _, p := range pending {
		b, err := json.Marshal(p.payload)
		if err != nil {
			continue
		}
		ev := events.Event{WorkspaceID: p.rt.WorkspaceID, AppID: p.rt.AppID, App: p.rt.Slug, Type: p.typ, Payload: b,
			Actor: events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"}}
		if inAutomation {
			ev.Depth, ev.CausationID, ev.Actor.Kind = cause.Depth+1, cause.EventID, "automation"
		}
		if ev, err := s.Bus.Publish(context.WithoutCancel(ctx), ev); err == nil {
			ids = append(ids, ev.ID)
		}
	}
	return ids
}

// EmitPlatform publishes a platform event (app.published, app.deleted).
func (s *Service) EmitPlatform(ctx context.Context, wsID, appID, appSlug, typ, actorID string, payload map[string]any) {
	if s.Bus == nil {
		return
	}
	b, _ := json.Marshal(payload)
	ev := events.Event{WorkspaceID: wsID, AppID: appID, App: appSlug, Type: typ, Payload: b, Actor: events.Actor{ID: actorID, Kind: "user"}}
	if actorID == "" {
		ev.Actor.Kind = "system"
	} else if u, err := s.GetUser(ctx, actorID); err == nil {
		ev.Actor.Email = u.Email
	}
	s.Bus.Publish(context.WithoutCancel(ctx), ev)
}
