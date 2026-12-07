package core

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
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
}

// ImportCSV loads CSV rows into one table of an app, as the caller: the same
// restricted role and flutics.* session settings as queries and actions, so
// RLS decides every row. It bypasses declared actions (and their require /
// hooks), so only internal users may use it. A dry run does everything in one
// transaction and rolls it back, so row errors include RLS and constraints.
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
	cols, idx, unmapped, err := importColumns(t, head, o)
	if err != nil {
		return nil, err
	}
	pgType := func(col string) string {
		if col == "id" {
			return "uuid"
		}
		if c := t.Column(col); c.Type == "file" {
			return "uuid"
		} else if pt, ok := manifest.PGType(c.Type); ok {
			return pt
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
	res := &ImportResult{DryRun: o.DryRun, Unmapped: unmapped, Errors: []ImportRowError{}}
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
		return finish(true)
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
		vals := make([]string, len(cols))
		for i, j := range idx {
			vals[i] = rec[j]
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
	sort.Slice(res.Errors, func(i, j int) bool { return res.Errors[i].Row < res.Errors[j].Row })
	return res, nil
}

// importColumns resolves headers to table columns: the target columns, the CSV
// index feeding each, and headers that were ignored.
func importColumns(t *manifest.Table, head []string, o ImportOpts) (cols []string, idx []int, unmapped []string, err error) {
	seen := map[string]bool{}
	for j, h := range head {
		h = strings.TrimSpace(h)
		col, ok := o.Mapping[h]
		if !ok {
			col = h
			if col != "id" && t.Column(col) == nil {
				unmapped = append(unmapped, h)
				continue
			}
		} else if col == "" {
			unmapped = append(unmapped, h)
			continue
		}
		if col != "id" && t.Column(col) == nil {
			return nil, nil, nil, errf(400, "column %q does not exist in table %s", col, t.Name)
		}
		if seen[col] {
			return nil, nil, nil, errf(400, "column %q is mapped more than once", col)
		}
		seen[col] = true
		cols, idx = append(cols, col), append(idx, j)
	}
	if len(cols) == 0 {
		return nil, nil, nil, errf(400, "no CSV header matches a column of %s; supply a mapping", t.Name)
	}
	for _, c := range t.Columns {
		if c.Required && c.Default == nil && !seen[c.Name] {
			return nil, nil, nil, errf(400, "required column %q is not mapped", c.Name)
		}
	}
	if o.Key != "" {
		if !seen[o.Key] {
			return nil, nil, nil, errf(400, "upsert key %q is not among the mapped columns", o.Key)
		}
		if c := t.Column(o.Key); o.Key != "id" && (c == nil || !c.Unique) {
			return nil, nil, nil, errf(400, "upsert key %q must be id or a unique column", o.Key)
		}
	}
	return cols, idx, unmapped, nil
}
