package core

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/manifest"
)

const (
	importBatchRows = 500
	importMaxErrors = 100
	importMaxParams = 60000 // Postgres allows 65535 bind parameters per statement
)

// ImportOpts configures ImportCSV.
type ImportOpts struct {
	Mapping map[string]string // CSV header -> column; unmapped headers that name a column map to it
	Key     string            // upsert column (id or a unique column); empty = plain insert
	Action  string            // declared insert_data (or upserting merge_data) action to run rows through; empty = the table's only candidate
	DryRun  bool
	Agent   bool // the call comes from an agent tool: needs the app's agent: all, like actions
}

type ImportRowError struct {
	Row   int    `json:"row"` // 1-based data row (the header is row 0)
	Error string `json:"error"`
}

type ImportResult struct {
	DryRun   bool             `json:"dry_run"`
	Rows     int              `json:"rows"`
	Written  int              `json:"written"` // inserted or updated
	Failed   int              `json:"failed"`
	Errors   []ImportRowError `json:"errors"` // first importMaxErrors only
	Unmapped []string         `json:"unmapped_headers"`
	Headers  []string         `json:"headers"`           // the CSV header row
	Columns  []string         `json:"columns"`           // arguments of the action a header can map to
	Problem  string           `json:"problem,omitempty"` // dry run only: the mapping is unusable (the real run returns 400)
}

// ImportCSV loads CSV rows into one table of an app through one of the table's
// declared actions: the action's access rules, require group, argument
// validation and rate limit apply to every row, and only the action's arguments
// can be imported. Rows run in batches as the caller (the same restricted role
// and flutics.* session settings as actions, so RLS decides every row). An
// action that does work a batch cannot repeat per row (assertions, mutations,
// emits, publishes, caches, after_commit, audit, file arguments) is rejected.
// A dry run does everything in one transaction and rolls it back.
func (s *Service) ImportCSV(ctx context.Context, appID, table string, src io.Reader, o ImportOpts, id *Identity) (*ImportResult, error) {
	if id.Kind != "" && id.Kind != "internal" {
		return nil, errf(403, "only internal users can import data")
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	if o.Agent && rt.M.AgentMode() != manifest.AgentAll {
		return nil, codedErr(403, "not_exposed", "this app does not expose writes to agents (set agent: all)")
	}
	t := rt.M.Table(table)
	if t == nil {
		return nil, errf(404, "table %q not found in %s", table, rt.Slug)
	}
	act, err := importAction(rt.M, t, o)
	if err != nil {
		return nil, err
	}
	aud, err := s.audienceForApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	if err := s.CheckRuntimeAccess(ctx, appID, id.UserID, rt.M, aud, id, "", act.ID); err != nil {
		return nil, err
	}
	if err := CheckTableAccess(id, t); err != nil {
		return nil, err
	}
	if act.Require != "" && !identityHasGroup(id, act.Require) {
		return nil, errf(403, "missing required group %s", act.Require)
	}
	if err := s.rateLimit(ctx, "a:"+runtimeRateKey(ctx, id, appID, act.ID), act.RateLimit); err != nil {
		return nil, err
	}
	if err := s.enforceActionQuota(ctx, rt, id.UserID); err != nil {
		return nil, err
	}
	r := csv.NewReader(src)
	r.FieldsPerRecord = -1
	r.ReuseRecord = true
	head, err := r.Read()
	if err != nil {
		return nil, errf(400, "CSV has no header row")
	}
	head = append([]string(nil), head...)
	head[0] = strings.TrimPrefix(head[0], "\ufeff")
	cols, idx, unmapped, err := importColumns(act, head, o)
	if err != nil {
		if e, ok := err.(*Error); ok && o.DryRun {
			// Keep the headers so a UI can still offer the mapping.
			res := &ImportResult{DryRun: true, Errors: []ImportRowError{}, Unmapped: []string{}, Headers: head, Problem: e.Msg, Columns: []string{}}
			for _, a := range act.Args {
				res.Columns = append(res.Columns, a.Name)
			}
			return res, nil
		}
		return nil, err
	}
	pgType := func(col string) string {
		if col == "id" {
			return "uuid"
		}
		if c := t.Column(col); c != nil {
			if pt, ok := manifest.PGType(c.Type); ok {
				return pt
			}
		}
		return "text"
	}
	tbl := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(t.Name)
	sqlFor := func(n int) string {
		var vals []string
		for i := 0; i < n; i++ {
			ph := make([]string, len(cols))
			for j, c := range cols {
				ph[j] = fmt.Sprintf("(nullif($%d::text, ''))::%s", i*len(cols)+j+1, pgType(c))
			}
			vals = append(vals, "("+strings.Join(ph, ", ")+")")
		}
		q := make([]string, len(cols))
		for i, c := range cols {
			q[i] = manifest.QuoteIdent(c)
		}
		sql := fmt.Sprintf("insert into %s (%s) values %s", tbl, strings.Join(q, ", "), strings.Join(vals, ", "))
		if o.Key != "" {
			var set []string
			for _, c := range q {
				if c != manifest.QuoteIdent(o.Key) {
					set = append(set, c+" = excluded."+c)
				}
			}
			sql += " on conflict (" + manifest.QuoteIdent(o.Key) + ")"
			if o.Key != "id" {
				sql += " where deleted_at is null" // unique columns are partial indexes (soft delete)
			}
			sql += " do "
			if len(set) == 0 {
				sql += "nothing"
			} else {
				sql += "update set " + strings.Join(set, ", ")
			}
		}
		return sql
	}
	batchMax := min(importBatchRows, importMaxParams/len(cols))
	res := &ImportResult{DryRun: o.DryRun, Unmapped: unmapped, Errors: []ImportRowError{}, Headers: head, Columns: []string{}}
	for _, a := range act.Args {
		res.Columns = append(res.Columns, a.Name)
	}
	var tx pgx.Tx
	finish := func(commit bool) error {
		if tx == nil {
			return nil
		}
		defer func() { tx = nil }()
		if commit {
			return tx.Commit(ctx)
		}
		return tx.Rollback(ctx)
	}
	defer finish(false)
	type row struct {
		n    int
		vals []string
	}
	var batch []row
	written := 0 // rows already counted against the table cache
	fail := func(n int, err error) {
		res.Failed++
		if len(res.Errors) < importMaxErrors {
			msg := err.Error()
			if e, ok := mapPgErr(err).(*Error); ok {
				msg = e.Msg
			}
			res.Errors = append(res.Errors, ImportRowError{Row: n, Error: msg})
		}
	}
	// exec runs one statement under a savepoint so a failing row never poisons the transaction.
	exec := func(rows []row) error {
		args := make([]any, 0, len(rows)*len(cols))
		for _, rw := range rows {
			for _, v := range rw.vals {
				args = append(args, v)
			}
		}
		if _, err := tx.Exec(ctx, "savepoint imp"); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, sqlFor(len(rows)), args...)
		if err != nil {
			if _, e := tx.Exec(ctx, "rollback to savepoint imp"); e != nil {
				return e
			}
			return err
		}
		res.Written += int(tag.RowsAffected())
		_, err = tx.Exec(ctx, "release savepoint imp")
		return err
	}
	// A real run commits per batch; a dry run keeps one transaction for the whole
	// file (so duplicates across batches show up) and rolls it back at the end.
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if o.Key == "" { // an upsert may only update, so the row cap is not checked for it
			if err := s.enforceRowsPerTable(ctx, rt, t.Name); err != nil {
				return err
			}
		}
		if tx == nil {
			var err error
			if tx, err = s.beginSession(ctx, rt, id, false, 0); err != nil {
				return err
			}
		}
		if err := exec(batch); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			for _, rw := range batch { // find the bad rows one by one
				if err := exec([]row{rw}); err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					fail(rw.n, err)
				}
			}
		}
		batch = batch[:0]
		if o.DryRun {
			return nil
		}
		if err := finish(true); err != nil {
			return err
		}
		if o.Key == "" {
			s.bumpCachedTableRows(rt.AppID, t.Name, int64(res.Written-written))
		}
		written = res.Written
		return nil
	}
	for n := 1; ; n++ {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		var pe *csv.ParseError
		if err != nil && !errors.As(err, &pe) {
			return nil, err // a read failure (not a malformed row) would repeat forever
		}
		res.Rows++
		if err != nil {
			fail(n, err)
			continue
		}
		if len(rec) != len(head) {
			fail(n, fmt.Errorf("expected %d fields, got %d", len(head), len(rec)))
			continue
		}
		vals, err := importValues(act, cols, idx, rec)
		if err != nil {
			fail(n, err)
			continue
		}
		batch = append(batch, row{n, vals})
		if len(batch) >= batchMax {
			if err := flush(); err != nil {
				return nil, mapPgErr(err)
			}
		}
	}
	if err := flush(); err != nil {
		return nil, mapPgErr(err)
	}
	if !o.DryRun && res.Written > 0 {
		s.AuditActionMutation(ctx, rt.WorkspaceID, id.UserID, rt.AppID, rt.Slug, act.ID, t.Name, "", cols, "ok", 0, id)
	}
	sort.Slice(res.Errors, func(i, j int) bool { return res.Errors[i].Row < res.Errors[j].Row })
	return res, nil
}

// importAction picks the declared action import runs rows through and rejects
// one a batch cannot honour.
func importAction(m *manifest.Manifest, t *manifest.Table, o ImportOpts) (*manifest.Action, error) {
	fits := func(a *manifest.Action) bool {
		if a.Table != t.Name || a.Hook != nil {
			return false
		}
		if o.Key == "" {
			return a.Kind == "insert_data"
		}
		return a.Kind == "merge_data" && a.Upsert && len(a.Key) == 1 && a.Key[0] == o.Key
	}
	var a *manifest.Action
	if o.Action != "" {
		if a = m.Action(o.Action); a == nil {
			return nil, errf(404, "action %q not found", o.Action)
		}
		if !fits(a) {
			return nil, errf(400, "action %q cannot import into %s%s", a.ID, t.Name, importWant(o))
		}
	} else {
		var ids []string
		for _, c := range m.Actions {
			if fits(c) {
				a, ids = c, append(ids, c.ID)
			}
		}
		switch len(ids) {
		case 0:
			return nil, errf(400, "table %s declares no action to import through%s", t.Name, importWant(o))
		case 1:
		default:
			return nil, errf(400, "table %s has several import actions (%s); choose one", t.Name, strings.Join(ids, ", "))
		}
	}
	if c := t.Column(o.Key); o.Key != "" && o.Key != "id" && (c == nil || !c.Unique) {
		return nil, errf(400, "upsert key %q must be id or a unique column", o.Key)
	}
	if len(a.Assertions)+len(a.Mutations)+len(a.AfterCommit)+len(a.Emits)+len(a.Publishes)+len(a.Caches) > 0 || a.Audit != nil {
		return nil, errf(400, "action %q declares assertions, mutations, emits, publishes, caches, audit or after_commit steps that cannot run per imported row; import is not available through it", a.ID)
	}
	for _, ar := range a.Args {
		if ar.Type == "file" {
			return nil, errf(400, "action %q takes a file argument, which cannot be imported", a.ID)
		}
	}
	return a, nil
}

func importWant(o ImportOpts) string {
	if o.Key == "" {
		return " (an insert_data action)"
	}
	return fmt.Sprintf(" (a merge_data action with upsert: true and key [%s])", o.Key)
}

// importValues validates one record against the action's arguments exactly as
// a normal call would and returns the text encoding of each target column.
func importValues(a *manifest.Action, cols []string, idx []int, rec []string) ([]string, error) {
	vals := make([]string, len(cols))
	for i, c := range cols {
		var ar *manifest.Arg
		for _, x := range a.Args {
			if x.Name == c {
				ar = x
			}
		}
		var raw any
		if j := idx[i]; j >= 0 && rec[j] != "" {
			raw = rec[j]
			switch ar.Type {
			case "boolean":
				b, err := strconv.ParseBool(strings.TrimSpace(rec[j]))
				if err != nil {
					return nil, fmt.Errorf("argument %q must be a boolean", c)
				}
				raw = b
			case "json":
				var v any
				if err := json.Unmarshal([]byte(rec[j]), &v); err != nil {
					return nil, fmt.Errorf("argument %q must be JSON", c)
				}
				raw = v
			}
		}
		v, err := ar.Coerce(raw)
		if err != nil {
			return nil, err
		}
		if v != nil {
			vals[i] = *v
		}
	}
	return vals, nil
}

// importColumns resolves headers to the action's arguments: the target columns
// (arguments with a default that no header feeds come last, index -1), the CSV
// index feeding each, and headers that were ignored.
func importColumns(a *manifest.Action, head []string, o ImportOpts) (cols []string, idx []int, unmapped []string, err error) {
	arg := func(n string) *manifest.Arg {
		for _, x := range a.Args {
			if x.Name == n {
				return x
			}
		}
		return nil
	}
	seen := map[string]bool{}
	for j, h := range head {
		h = strings.TrimSpace(h)
		col, ok := o.Mapping[h]
		if !ok {
			col = h
			if arg(col) == nil {
				unmapped = append(unmapped, h)
				continue
			}
		} else if col == "" {
			unmapped = append(unmapped, h)
			continue
		}
		if arg(col) == nil {
			return nil, nil, nil, errf(400, "%q is not an argument of action %s", col, a.ID)
		}
		if seen[col] {
			return nil, nil, nil, errf(400, "column %q is mapped more than once", col)
		}
		seen[col] = true
		cols, idx = append(cols, col), append(idx, j)
	}
	if len(cols) == 0 {
		return nil, nil, nil, errf(400, "no CSV header matches an argument of %s; supply a mapping", a.ID)
	}
	for _, x := range a.Args {
		if seen[x.Name] {
			continue
		}
		if o.Key != "" && x.Name != o.Key {
			continue // like a merge_data call: absent arguments are left alone
		}
		if x.Default != nil {
			cols, idx = append(cols, x.Name), append(idx, -1)
		} else if !x.Optional {
			return nil, nil, nil, errf(400, "required column %q is not mapped", x.Name)
		}
	}
	if o.Key != "" && !seen[o.Key] {
		return nil, nil, nil, errf(400, "upsert key %q is not among the mapped columns", o.Key)
	}
	return cols, idx, unmapped, nil
}
