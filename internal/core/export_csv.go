package core

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
)

// ExportOpts selects the view to export: the same shape a table view has.
type ExportOpts struct {
	Columns []string          // default: id plus every manifest column
	Filter  map[string]string // column = value (compared as text)
	Q       string            // case-insensitive substring over text and enum columns
	Sort    string            // column, "-column" for descending; default created_at
	Limit   int               // 0 = all rows
	Agent   bool              // call from an agent tool: refused when the app says agent: none
	// OnStart runs once the query is accepted, before the first byte is written.
	OnStart func()
}

// ExportCSV streams a table (or a filtered, sorted view of it) as CSV, as the
// caller: a read-only session under the app's restricted role, so RLS decides
// which rows exist. Text cells that start with = + - @ are prefixed with a
// quote so a spreadsheet does not run them as formulas.
func (s *Service) ExportCSV(ctx context.Context, appID, table string, w io.Writer, o ExportOpts, id *Identity) (rows int, err error) {
	if id.Kind != "" && id.Kind != "internal" {
		return 0, errf(403, "only internal users can export data")
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return 0, err
	}
	if o.Agent && rt.M.AgentMode() == manifest.AgentNone {
		return 0, codedErr(403, "not_exposed", "this app is not exposed to agents")
	}
	t := rt.M.Table(table)
	if t == nil {
		return 0, errf(404, "table %q not found in %s", table, rt.Slug)
	}
	known := func(c string) bool { return c == "id" || t.Column(c) != nil }
	cols := o.Columns
	if len(cols) == 0 {
		cols = []string{"id"}
		for _, c := range t.Columns {
			cols = append(cols, c.Name)
		}
	}
	var sel []string
	isText := make([]bool, len(cols))
	for i, c := range cols {
		if !known(c) {
			return 0, errf(400, "column %q does not exist in table %s", c, t.Name)
		}
		sel = append(sel, manifest.QuoteIdent(c)+"::text")
		isText[i] = c != "id" && (t.Column(c).Type == "text" || t.Column(c).Type == "enum")
	}
	var where []string
	var args []any
	for c, v := range o.Filter {
		if !known(c) {
			return 0, errf(400, "cannot filter on unknown column %q", c)
		}
		args = append(args, v)
		where = append(where, fmt.Sprintf("%s::text = $%d", manifest.QuoteIdent(c), len(args)))
	}
	if o.Q != "" {
		var ors []string
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(o.Q)+"%")
		for _, c := range t.Columns {
			if c.Type == "text" || c.Type == "enum" {
				ors = append(ors, fmt.Sprintf("%s ilike $%d", manifest.QuoteIdent(c.Name), len(args)))
			}
		}
		if len(ors) > 0 {
			where = append(where, "("+strings.Join(ors, " or ")+")")
		}
	}
	order := "created_at, id"
	if o.Sort != "" {
		c, dir := strings.TrimPrefix(o.Sort, "-"), " asc"
		if strings.HasPrefix(o.Sort, "-") {
			dir = " desc"
		}
		if !known(c) {
			return 0, errf(400, "cannot sort by unknown column %q", c)
		}
		order = manifest.QuoteIdent(c) + dir + ", id"
	}
	sql := fmt.Sprintf("select %s from %s.%s", strings.Join(sel, ", "), manifest.QuoteIdent(rt.Schema), manifest.QuoteIdent(t.Name))
	if len(where) > 0 {
		sql += " where " + strings.Join(where, " and ")
	}
	sql += " order by " + order
	if o.Limit > 0 {
		sql += fmt.Sprintf(" limit %d", o.Limit)
	}
	if err := s.enforceActionQuota(ctx, rt, id.UserID); err != nil {
		return 0, err
	}
	tx, err := s.beginSession(ctx, rt, id, true, s.Cfg.MaxActionTimeout)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rs, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return 0, mapPgErr(err)
	}
	defer rs.Close()
	if o.OnStart != nil {
		o.OnStart()
	}
	cw := csv.NewWriter(w)
	cw.Write(cols)
	rec := make([]string, len(cols))
	for rs.Next() {
		vals, err := rs.Values()
		if err != nil {
			return rows, err
		}
		for i, v := range vals {
			rec[i] = ""
			if v != nil {
				rec[i] = v.(string)
			}
			if isText[i] && rec[i] != "" && strings.ContainsRune("=+-@\t\r", rune(rec[i][0])) {
				rec[i] = "'" + rec[i]
			}
		}
		if err := cw.Write(rec); err != nil {
			return rows, err
		}
		if rows++; rows%1000 == 0 {
			cw.Flush()
			if err := cw.Error(); err != nil {
				return rows, err
			}
		}
	}
	if err := rs.Err(); err != nil {
		return rows, mapPgErr(err)
	}
	cw.Flush()
	return rows, cw.Error()
}
