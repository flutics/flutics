package core

import (
	"context"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// safePath resolves the server's own SQL. pg_temp is last, so a temporary table
// an app leaves behind never shadows a platform table.
const safePath = "pg_catalog, public, pg_temp"

// appSession is the state shared by a transaction and its savepoints.
type appSession struct {
	role     string // app role that contained SQL runs as
	path     string // search_path of contained SQL
	server   bool   // statements are the server's own, not the app's
	readOnly bool
	ran      bool   // app SQL ran in this transaction
	dirty    bool   // app SQL ran since the last restore
	restore  string // puts back every setting the server's SQL depends on
	columns  *columnCache
}

// appTx keeps app SQL and the server's SQL apart in one transaction. The
// connection always has the server's role. App SQL runs inside a SECURITY
// DEFINER function owned by the app's role (manifest.Runners), where Postgres
// refuses every role change. SET ROLE alone would not hold it: a trigger, a
// column default or a policy could RESET ROLE.
//
// App SQL can still change session settings, cursors and prepared statements,
// so settings are restored before the server's next statement, no statement here
// is a named one, and the pool resets the connection afterwards.
type appTx struct {
	pgx.Tx
	*appSession
	savepoint bool
}

// newAppTx wraps tx for contained SQL as role. settings are the transaction's
// name/value pairs; they are applied now and after app SQL ran.
func newAppTx(ctx context.Context, tx pgx.Tx, role, path string, settings [][2]string) (*appTx, error) {
	t := &appTx{Tx: tx, appSession: &appSession{role: role, path: path, restore: restoreSQL(settings), columns: &columnCache{}, dirty: true}}
	return t, t.clean(ctx)
}

// newServerTx wraps a platform transaction that runs some steps as an app role.
func newServerTx(ctx context.Context, tx pgx.Tx, role, path string, settings ...[2]string) (*appTx, error) {
	var org string
	if err := tx.QueryRow(ctx, `select coalesce(current_setting('flutics.org_id', true), '')`).Scan(&org); err != nil {
		return nil, err
	}
	t, err := newAppTx(ctx, tx, role, path, append(settings, [2]string{"flutics.org_id", org}))
	if err == nil {
		t.server = true
	}
	return t, err
}

// asAppTx returns the wrapped transaction; app SQL must never run on another one.
func asAppTx(tx any) (*appTx, error) {
	if t, ok := tx.(*appTx); ok {
		return t, nil
	}
	return nil, fmt.Errorf("app SQL needs a contained transaction, got %T", tx)
}

// restoreSQL avoids string escapes and operators: app SQL may have changed how
// the server parses either.
func restoreSQL(settings [][2]string) string {
	var b strings.Builder
	b.WriteString("reset all; select ")
	for _, s := range append(settings, [2]string{"search_path", safePath}) {
		fmt.Fprintf(&b, "pg_catalog.set_config('%s', %s, true), ", s[0], hexText(s[1]))
	}
	return strings.TrimSuffix(b.String(), ", ")
}

func hexText(s string) string {
	return fmt.Sprintf("pg_catalog.convert_from(pg_catalog.decode('%s', 'hex'), 'UTF8')", hex.EncodeToString([]byte(s)))
}

// clean makes the session safe for the server's own SQL.
func (t *appTx) clean(ctx context.Context) error {
	if !t.dirty {
		return nil
	}
	if _, err := t.Tx.Exec(ctx, t.restore, pgx.QueryExecModeSimpleProtocol); err != nil {
		return err
	}
	t.dirty = false
	return nil
}

func (t *appTx) markApp() {
	t.ran, t.dirty = true, true
	t.Conn().PgConn().CustomData()[db.RanAppSQL] = true
}

// asServer runs fn's statements as the server; asRole runs them as an app role.
func (t *appTx) asServer(fn func() error) error { return t.as(t.role, true, fn) }

func (t *appTx) asRole(role string, fn func() error) error { return t.as(role, false, fn) }

func (t *appTx) as(role string, server bool, fn func() error) error {
	prevRole, prevServer := t.role, t.server
	t.role, t.server = role, server
	defer func() { t.role, t.server = prevRole, prevServer }()
	return fn()
}

func (t *appTx) Begin(ctx context.Context) (pgx.Tx, error) {
	sp, err := t.Tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &appTx{Tx: sp, appSession: t.appSession, savepoint: true}, nil
}

func (t *appTx) Rollback(ctx context.Context) error {
	if t.savepoint && t.ran {
		t.dirty = true // settings go back to those at the savepoint, which app SQL may have made
	}
	return t.Tx.Rollback(ctx)
}

// Commit ends the transaction with no app code left to run at commit: that code
// would run as the server's role. Deferred triggers run now, contained; open
// cursors are closed, because a WITH HOLD query is executed at commit.
func (t *appTx) Commit(ctx context.Context) error {
	if t.savepoint {
		return t.Tx.Commit(ctx)
	}
	if t.readOnly {
		return t.Tx.Rollback(ctx)
	}
	if !t.ran {
		return t.Tx.Commit(ctx)
	}
	results, err := t.Conn().PgConn().Exec(ctx, fmt.Sprintf(
		"select %s.%s(%s, 'set constraints all immediate', null); close all; %s; %s",
		manifest.QuoteIdent(manifest.ExecSchema), manifest.QuoteIdent(manifest.Runners(t.role)[1].Name), hexText(t.path), t.restore,
		deferrableTriggers+` and c.oid in (select l.relation from pg_catalog.pg_locks l where l.locktype = 'relation' and l.pid = pg_catalog.pg_backend_pid()) limit 1`)).ReadAll()
	if err != nil {
		t.Tx.Rollback(ctx)
		return err
	}
	t.dirty = false
	if last := results[len(results)-1]; len(last.Rows) > 0 {
		t.Tx.Rollback(ctx)
		return errDeferrable(string(last.Rows[0][0]))
	}
	return t.Tx.Commit(ctx)
}

// deferrableTriggers finds triggers that can still run app code at commit, after
// SET CONSTRAINTS: one can defer another. Deferrable foreign, primary and unique
// keys only run Postgres's own checks.
const deferrableTriggers = `select n.nspname || '.' || c.relname from pg_catalog.pg_trigger t
	join pg_catalog.pg_class c on c.oid = t.tgrelid join pg_catalog.pg_namespace n on n.oid = c.relnamespace
	where t.tgdeferrable and t.tgenabled <> 'D' and not exists (select 1 from pg_catalog.pg_constraint k where k.oid = t.tgconstraint and k.contype in ('f', 'p', 'u'))`

func errDeferrable(table string) error {
	return errf(422, "%s has a deferrable constraint trigger or exclusion constraint, which is not supported; make it not deferrable", table)
}

func (t *appTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if t.server {
		if err := t.clean(ctx); err != nil {
			return pgconn.CommandTag{}, err
		}
		if len(args) > 0 {
			args = append([]any{pgx.QueryExecModeCacheDescribe}, args...)
		}
		return t.Tx.Exec(ctx, sql, args...)
	}
	call, err := t.call(1, sql, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	var n int64
	if err := t.Tx.QueryRow(ctx, "select "+call.fn, call.args...).Scan(&n); err != nil {
		return pgconn.CommandTag{}, err
	}
	return pgconn.NewCommandTag("EXECUTE " + strconv.FormatInt(n, 10)), nil
}

func (t *appTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if t.server {
		if err := t.clean(ctx); err != nil {
			return nil, err
		}
		return t.Tx.Query(ctx, sql, append([]any{pgx.QueryExecModeCacheDescribe}, args...)...)
	}
	key := t.role + "\x00" + t.path + "\x00" + sql
	cols, ok := t.columns.get(key)
	if !ok {
		var err error
		if cols, err = t.describe(ctx, sql, args); err != nil {
			return nil, err
		}
		t.columns.put(key, cols)
	}
	call, err := t.call(0, sql, args)
	if err != nil {
		return nil, err
	}
	rows, err := t.Tx.Query(ctx, fmt.Sprintf("select %s from %s as t(%s)", cols.names, call.fn, cols.types), call.args...)
	if err != nil {
		t.columns.drop(key)
		return nil, err
	}
	return &appRows{Rows: rows, failed: func() { t.columns.drop(key) }}, nil
}

func (t *appTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, err := t.Query(ctx, sql, args...)
	return appRow{rows, err}
}

type appRow struct {
	rows pgx.Rows
	err  error
}

func (r appRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	r.rows.Close()
	return r.rows.Err()
}

// appRows forgets the columns of a query that failed: an app's schema can
// change without a new version.
type appRows struct {
	pgx.Rows
	failed func()
}

func (r *appRows) Close() {
	r.Rows.Close()
	if r.Rows.Err() != nil {
		r.failed()
	}
}

// Batches, copies and named statements would bypass the containment.
func (t *appTx) SendBatch(context.Context, *pgx.Batch) pgx.BatchResults {
	panic("appTx: SendBatch is not contained")
}
func (t *appTx) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, fmt.Errorf("appTx: CopyFrom is not contained")
}
func (t *appTx) Prepare(context.Context, string, string) (*pgconn.StatementDescription, error) {
	return nil, fmt.Errorf("appTx: Prepare is not contained")
}

type runnerCall struct {
	fn   string
	args []any
}

// call builds the call of one of the role's runners. App SQL may have changed
// search_path, so every name in it is qualified and it uses no operator.
func (t *appTx) call(runner int, sql string, args []any) (runnerCall, error) {
	inner, err := manifest.RunnerParams(sql)
	if err != nil {
		return runnerCall{}, errf(400, "%v", err)
	}
	params, err := textArray(args)
	if err != nil {
		return runnerCall{}, err
	}
	t.markApp()
	return runnerCall{
		fn: fmt.Sprintf("%s.%s($1::pg_catalog.text, $2::pg_catalog.text, $3::pg_catalog.text[])",
			manifest.QuoteIdent(manifest.ExecSchema), manifest.QuoteIdent(manifest.Runners(t.role)[runner].Name)),
		args: []any{pgx.QueryExecModeExec, t.path, inner, params},
	}, nil
}

// check parses and type-checks sql without running it. Even parsing can run app
// code (an array literal of a domain with a CHECK), so it is contained too.
func (t *appTx) check(ctx context.Context, sql string) error {
	if _, err := t.Exec(ctx, "prepare flutics_check(pg_catalog.text[]) as "+sql); err != nil {
		return err
	}
	_, err := t.Exec(ctx, "deallocate flutics_check")
	return err
}

// resultColumns is the select list and the column definition list of a runner call.
type resultColumns struct{ names, types string }

type columnCache struct {
	sync.Mutex
	m map[string]resultColumns
}

func (c *columnCache) get(key string) (resultColumns, bool) {
	c.Lock()
	defer c.Unlock()
	v, ok := c.m[key]
	return v, ok
}

func (c *columnCache) put(key string, v resultColumns) {
	c.Lock()
	defer c.Unlock()
	if c.m == nil || len(c.m) >= 1000 { // metric SQL varies per request
		c.m = map[string]resultColumns{}
	}
	c.m[key] = v
}

func (c *columnCache) drop(key string) {
	c.Lock()
	defer c.Unlock()
	delete(c.m, key)
}

// describe learns the columns of a query. The runner opens a cursor for it, and
// describing a cursor runs nothing. That gives the names, but a domain's base type
// in place of the domain, so the types come from preparing the query.
func (t *appTx) describe(ctx context.Context, sql string, args []any) (resultColumns, error) {
	call, err := t.call(2, sql, args)
	if err != nil {
		return resultColumns{}, err
	}
	var cursor string
	if err := t.Tx.QueryRow(ctx, "select "+call.fn, call.args...).Scan(&cursor); err != nil {
		return resultColumns{}, err
	}
	fields, err := describeCursor(ctx, t.Conn(), cursor)
	if err != nil {
		return resultColumns{}, err
	}
	if _, err := t.Exec(ctx, "prepare flutics_check(pg_catalog.text[]) as "+sql); err != nil {
		return resultColumns{}, err
	}
	var names []string
	if err := t.asServer(func() error {
		return t.QueryRow(ctx, `select array_agg(quote_ident(n.nspname) || '.' || quote_ident(y.typname) order by u.i)
			from pg_prepared_statements s, unnest(s.result_types::oid[]) with ordinality u(typ, i)
			join pg_type y on y.oid = u.typ join pg_namespace n on n.oid = y.typnamespace where s.name = 'flutics_check'`).Scan(&names)
	}); err != nil {
		return resultColumns{}, err
	}
	if _, err := t.Exec(ctx, "deallocate flutics_check"); err != nil {
		return resultColumns{}, err
	}
	if len(fields) == 0 || len(names) != len(fields) {
		return resultColumns{}, errf(422, "query returns no usable columns")
	}
	sel, defs := make([]string, len(fields)), make([]string, len(fields))
	for i, f := range fields {
		sel[i] = fmt.Sprintf("c%d as %s", i, manifest.QuoteIdent(string(f.Name)))
		defs[i] = fmt.Sprintf("c%d %s", i, names[i])
	}
	return resultColumns{strings.Join(sel, ", "), strings.Join(defs, ", ")}, nil
}

// describeCursor returns the columns of an open cursor and closes it.
func describeCursor(ctx context.Context, conn *pgx.Conn, cursor string) ([]pgproto3.FieldDescription, error) {
	pc := conn.PgConn()
	fe := pc.Frontend()
	fe.SendDescribe(&pgproto3.Describe{ObjectType: 'P', Name: cursor})
	fe.SendClose(&pgproto3.Close{ObjectType: 'P', Name: cursor})
	fe.SendSync(&pgproto3.Sync{})
	if err := fe.Flush(); err != nil {
		conn.Close(ctx)
		return nil, err
	}
	var fields []pgproto3.FieldDescription
	var failed error
	for {
		msg, err := pc.ReceiveMessage(ctx)
		if err != nil {
			conn.Close(ctx) // the rest of the reply is still on its way
			return nil, err
		}
		switch m := msg.(type) {
		case *pgproto3.RowDescription:
			for _, f := range m.Fields {
				f.Name = append([]byte(nil), f.Name...) // points into the read buffer
				fields = append(fields, f)
			}
		case *pgproto3.ErrorResponse:
			failed = pgconn.ErrorResponseToPgError(m)
		case *pgproto3.ReadyForQuery:
			return fields, failed
		}
	}
}

// textArray renders query parameters as one Postgres text array.
func textArray(args []any) (string, error) {
	out := make([]string, len(args))
	for i, a := range args {
		s, ok, err := textParam(a)
		if err != nil {
			return "", fmt.Errorf("parameter %d: %w", i+1, err)
		}
		if !ok {
			out[i] = "NULL"
			continue
		}
		out[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return "{" + strings.Join(out, ",") + "}", nil
}

// textParam returns a parameter as text, or false for SQL null.
func textParam(a any) (string, bool, error) {
	switch x := a.(type) {
	case nil:
		return "", false, nil
	case string:
		return x, true, nil
	case []byte:
		return string(x), x != nil, nil
	case json.RawMessage:
		return string(x), x != nil, nil
	case time.Time:
		return x.Format(time.RFC3339Nano), true, nil
	}
	v := reflect.ValueOf(a)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return "", false, nil
	}
	if x, ok := a.(driver.Valuer); ok {
		dv, err := x.Value()
		if err != nil {
			return "", false, err
		}
		return textParam(dv)
	}
	if x, ok := a.(fmt.Stringer); ok {
		return x.String(), true, nil
	}
	switch v.Kind() {
	case reflect.Pointer:
		return textParam(v.Elem().Interface())
	case reflect.String:
		return v.String(), true, nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits()), true, nil
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprint(a), true, nil
	}
	return "", false, fmt.Errorf("unsupported type %T", a)
}

// ensureRunners installs the runners of the given roles where they are missing
// or not as this version expects them. tx runs as the server's role.
func ensureRunners(ctx context.Context, tx pgx.Tx, roles ...string) error {
	for _, role := range roles {
		if ok, err := hasRunners(ctx, tx, role); err != nil {
			return err
		} else if ok {
			continue
		}
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('flutics_exec', 0))`); err != nil {
			return err
		}
		if ok, err := hasRunners(ctx, tx, role); err != nil {
			return err
		} else if ok { // another instance was faster
			continue
		}
		// Made here and not in a migration: with FLUTICS_DATABASE_MIGRATE_URL
		// another role migrates, and this one must own the schema.
		var exists bool
		var server string
		if err := tx.QueryRow(ctx, `select to_regnamespace($1) is not null, current_user`, manifest.ExecSchema).Scan(&exists, &server); err != nil {
			return err
		}
		var stmts []string
		if !exists {
			stmts = append(stmts, "create schema "+manifest.ExecSchema, "revoke all on schema "+manifest.ExecSchema+" from public")
		}
		for _, sql := range append(stmts, manifest.RunnerSQL(role, server)...) {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return fmt.Errorf("runner for %s: %w", role, err)
			}
		}
	}
	return nil
}

func hasRunners(ctx context.Context, q querier, role string) (bool, error) {
	var names, bodies []string
	for _, r := range manifest.Runners(role) {
		names, bodies = append(names, r.Name), append(bodies, r.Body)
	}
	var n int
	err := q.QueryRow(ctx, `select count(*) from unnest($1::text[], $2::text[]) w(name, body)
		join pg_proc p on p.proname = w.name and p.prosrc = w.body and p.prosecdef
		join pg_namespace s on s.oid = p.pronamespace and s.nspname = $3
		join pg_roles r on r.oid = p.proowner and r.rolname = $4
		where has_function_privilege(p.oid, 'execute')`, names, bodies, manifest.ExecSchema, role).Scan(&n)
	return n == len(names), err
}

// serverOwned finds an app without an owner role, or with a function, table or
// view that another role owns. A SECURITY DEFINER function or a view left with
// the server's role would run as the server, even when a runner calls it.
const serverOwned = `select not exists (select 1 from pg_roles where rolname = $2)
	or exists (select 1 from pg_proc p join pg_namespace n on n.oid = p.pronamespace join pg_roles r on r.oid = p.proowner
		where n.nspname = $1 and r.rolname <> $2)
	or exists (select 1 from pg_class c join pg_namespace n on n.oid = c.relnamespace join pg_roles r on r.oid = c.relowner
		where n.nspname = $1 and r.rolname <> $2 and c.relkind in ('r', 'p', 'v', 'm')
		and c.relname not in ('flutics_users', 'flutics_groups', 'flutics_group_members'))`

func contained(ctx context.Context, q querier, n manifest.Names) (bool, error) {
	var foreign bool
	if err := q.QueryRow(ctx, serverOwned, n.Schema, n.Owner).Scan(&foreign); err != nil || foreign {
		return false, err
	}
	for _, role := range []string{n.Role, n.Owner} {
		if ok, err := hasRunners(ctx, q, role); err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// containApp makes an app safe to run before any of its SQL does. An app that
// was last published before owner roles or runners existed gets them here, and
// its objects move to the owner role. tx runs as the server's role.
func containApp(ctx context.Context, tx pgx.Tx, n manifest.Names) error {
	if ok, err := contained(ctx, tx, n); err != nil || ok {
		return err
	}
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('flutics_exec', 0))`); err != nil {
		return err
	}
	var foreign bool
	if err := tx.QueryRow(ctx, serverOwned, n.Schema, n.Owner).Scan(&foreign); err != nil {
		return err
	}
	if foreign {
		if err := execAll(ctx, tx, manifest.OwnerSQL(n)); err != nil {
			return fmt.Errorf("move %s to its owner role: %w", n.Schema, err)
		}
	}
	return ensureRunners(ctx, tx, n.Role, n.Owner)
}

// ensureContained runs containApp in its own transaction when it has work to do.
func (s *Service) ensureContained(ctx context.Context, schema string) error {
	n := names("", "", schema)
	if ok, err := contained(ctx, s.DB, n); err != nil || ok {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "set local lock_timeout = '10s'"); err != nil {
			return err
		}
		return containApp(ctx, tx, n)
	})
}

// ownerTx starts a read-only transaction whose SQL runs as the app's owner role,
// which the row-level policies do not filter.
func (s *Service) ownerTx(ctx context.Context, rt *appRuntime) (*appTx, error) {
	raw, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	t, err := newAppTx(ctx, raw, rt.Owner, manifest.QuoteIdent(rt.Schema)+", flutics_rt", nil)
	if err != nil {
		raw.Rollback(ctx)
		return nil, err
	}
	t.readOnly, t.columns = true, &rt.columns
	return t, nil
}
