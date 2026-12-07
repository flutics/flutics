package manifest

import (
	"fmt"
	"strings"
)

// Aggregate declares a read-only report (group-by, date bucket, metrics,
// filters) that compiles to a plain SELECT at validation. The result is an
// ordinary query: it runs under the app role with the caller's RLS, and the
// server's row/byte caps apply on top of Limit.
type Aggregate struct {
	Table string `json:"table" yaml:"table"`
	// Columns declares the name and type of an imported export view's columns
	// (required when Table is an import, rejected for the app's own tables). A
	// publish checks them against the exporter's declared export columns.
	Columns map[string]string `json:"columns,omitempty" yaml:"columns"`
	GroupBy []string          `json:"group_by,omitempty" yaml:"group_by"`
	Bucket  *AggBucket        `json:"bucket,omitempty" yaml:"bucket"`
	Metrics []*AggMetric      `json:"metrics" yaml:"metrics"`
	Filters []*AggFilter      `json:"filters,omitempty" yaml:"filters"`
	Limit   int               `json:"limit,omitempty" yaml:"limit"`
	// noLimit omits the LIMIT: the semantic layer joins aggregates, so the cap
	// applies to the combined query (a limit per side would drop groups).
	noLimit bool
}

type AggBucket struct {
	Column string `json:"column" yaml:"column"`
	By     string `json:"by" yaml:"by"` // day | week | month
	As     string `json:"as,omitempty" yaml:"as"`
}

type AggMetric struct {
	Fn     string `json:"fn" yaml:"fn"` // count | sum | avg | min | max
	Column string `json:"column,omitempty" yaml:"column"`
	As     string `json:"as" yaml:"as"`
}

// AggFilter compares a column with a declared query arg. An omitted
// (optional) arg disables the filter.
type AggFilter struct {
	Column string `json:"column" yaml:"column"`
	Op     string `json:"op" yaml:"op"` // eq ne gt gte lt lte
	Arg    string `json:"arg" yaml:"arg"`
}

const (
	aggDefaultLimit = 1000
	aggMaxLimit     = 10000
)

var aggOps = map[string]string{"eq": "=", "ne": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<="}

// platformColType gives the type of the platform-managed columns.
func platformColType(n string) string {
	switch n {
	case "id", "created_by", "updated_by", "deleted_by":
		return "uuid"
	}
	return "timestamp"
}

// compileAggregate returns the SELECT for a, reporting every problem on r.
func compileAggregate(r *Result, p string, m *Manifest, q *Query) (string, bool) {
	a := q.Aggregate
	ok := true
	fail := func(path, f string, args ...any) { r.err(p+".aggregate"+path, f, args...); ok = false }
	t := m.Table(a.Table)
	var colType func(string) (string, bool)
	switch {
	case t != nil:
		if len(a.Columns) > 0 {
			fail(".columns", "only valid on an imported export")
		}
		colType = func(name string) (string, bool) {
			if c := t.Column(name); c != nil {
				return c.Type, true
			}
			if isPlatformCol(name) {
				return platformColType(name), true
			}
			return "", false
		}
	case importedName(m, a.Table):
		if len(a.Columns) == 0 {
			fail(".columns", "declare the columns of imported export %q", a.Table)
			return "", false
		}
		for n, ty := range a.Columns {
			if _, ok := PGType(ty); !ok || !identRe.MatchString(n) {
				fail(".columns."+n, "needs a lowercase column name and a column type, got %q", ty)
			}
		}
		colType = func(name string) (string, bool) { ty, ok := a.Columns[name]; return ty, ok }
	default:
		fail(".table", "unknown table %q", a.Table)
		return "", false
	}
	if q.Connection != "" {
		fail("", "only supported on Flutics Postgres")
	}
	if a.noLimit {
		a.Limit = 1
	}
	if a.Limit < 0 || a.Limit > aggMaxLimit {
		fail(".limit", "must be from 1 to %d", aggMaxLimit)
	}
	if a.Limit == 0 {
		a.Limit = aggDefaultLimit
	}
	var sel, grp []string
	names := map[string]bool{}
	use := func(path, as string) bool {
		if !identRe.MatchString(as) {
			fail(path, "%q must be a lowercase identifier", as)
			return false
		}
		if names[as] {
			fail(path, "duplicate output name %q", as)
			return false
		}
		names[as] = true
		return true
	}
	for i, g := range a.GroupBy {
		path := fmt.Sprintf(".group_by[%d]", i)
		if _, found := colType(g); !found {
			fail(path, "unknown column %q", g)
		} else if use(path, g) {
			sel = append(sel, `"`+g+`"`)
			grp = append(grp, `"`+g+`"`)
		}
	}
	order := ""
	if b := a.Bucket; b != nil {
		ct, found := colType(b.Column)
		if !found {
			fail(".bucket.column", "unknown column %q", b.Column)
		} else if ct != "date" && ct != "timestamp" {
			fail(".bucket.column", "must be a date or timestamp column")
		}
		if b.By != "day" && b.By != "week" && b.By != "month" {
			fail(".bucket.by", "must be day, week or month")
		}
		if b.As == "" {
			b.As = "bucket"
		}
		if found && use(".bucket.as", b.As) && (b.By == "day" || b.By == "week" || b.By == "month") {
			// date_trunc on timestamptz uses the session time zone (UTC on the app role).
			e := fmt.Sprintf(`date_trunc('%s', "%s")`, b.By, b.Column)
			sel = append(sel, e+` as "`+b.As+`"`)
			grp = append(grp, e)
			order = e
		}
	}
	if len(a.Metrics) == 0 {
		fail(".metrics", "at least one metric is required")
	}
	for i, mt := range a.Metrics {
		path := fmt.Sprintf(".metrics[%d]", i)
		if !use(path+".as", mt.As) {
			continue
		}
		switch mt.Fn {
		case "count":
			if mt.Column == "" {
				sel = append(sel, `count(*) as "`+mt.As+`"`)
				continue
			}
			if _, found := colType(mt.Column); !found {
				fail(path+".column", "unknown column %q", mt.Column)
				continue
			}
			sel = append(sel, `count("`+mt.Column+`") as "`+mt.As+`"`)
		case "sum", "avg", "min", "max":
			ct, found := colType(mt.Column)
			switch {
			case !found:
				fail(path+".column", "unknown column %q", mt.Column)
			case (mt.Fn == "sum" || mt.Fn == "avg") && !isNumericType(ct):
				fail(path+".column", "%s needs a numeric column", mt.Fn)
			case (mt.Fn == "min" || mt.Fn == "max") && (ct == "json" || ct == "boolean" || ct == "file" || ct == "uuid" || ct == "user" || ct == "ref"):
				fail(path+".column", "%s needs a numeric, text, date or timestamp column", mt.Fn)
			default:
				sel = append(sel, fmt.Sprintf(`%s("%s") as "%s"`, mt.Fn, mt.Column, mt.As))
			}
		default:
			fail(path+".fn", "must be count, sum, avg, min or max")
		}
	}
	var where []string
	for i, f := range a.Filters {
		path := fmt.Sprintf(".filters[%d]", i)
		op, opOK := aggOps[f.Op]
		if !opOK {
			fail(path+".op", "must be eq, ne, gt, gte, lt or lte")
		}
		if _, found := colType(f.Column); !found {
			fail(path+".column", "unknown column %q", f.Column)
		}
		var argType string
		for _, ar := range q.Args {
			if ar.Name == f.Arg {
				argType = ar.Type
			}
		}
		if argType == "" {
			argType = ReservedArgs[f.Arg]
		}
		if argType == "" {
			fail(path+".arg", "arg %q is not declared in args", f.Arg)
		} else if ct, found := colType(f.Column); found {
			cp, _ := PGType(ct)
			ap, _ := PGType(argType)
			dates := (cp == "date" || cp == "timestamptz") && (ap == "date" || ap == "timestamptz")
			if cp != ap && !dates {
				fail(path+".arg", "arg %q (%s) does not match column %q (%s)", f.Arg, argType, f.Column, ct)
			}
			if f.Op != "eq" && f.Op != "ne" && (cp == "uuid" || cp == "jsonb" || cp == "boolean") {
				fail(path+".op", "%s columns only support eq and ne", ct)
			}
		}
		if ok && opOK {
			where = append(where, fmt.Sprintf(`(:%s is null or "%s" %s :%s)`, f.Arg, f.Column, op, f.Arg))
		}
	}
	if !ok {
		return "", false
	}
	sql := "select " + strings.Join(sel, ", ") + ` from "` + a.Table + `"`
	if len(where) > 0 {
		sql += " where " + strings.Join(where, " and ")
	}
	if len(grp) > 0 {
		sql += " group by " + strings.Join(grp, ", ")
	}
	if order != "" {
		sql += " order by " + order
	}
	if a.noLimit {
		return sql, true
	}
	return sql + fmt.Sprintf(" limit %d", a.Limit), true
}

// importedName reports whether name is the export an import of m brings in.
func importedName(m *Manifest, name string) bool {
	for _, ref := range m.ParsedImports() {
		if ref.Export == name {
			return true
		}
	}
	return false
}
