package manifest

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
)

// PostgreSQL also calls a one-argument function that is written as a field,
// (value).fn or alias.fn, when there is no column of that name. This file tells
// real columns from such calls. Every rule errs towards "not a column": a wrong
// yes would let a query skip the function rules.

// sqlScope holds what a statement names, over all its nesting levels.
type sqlScope struct {
	allowed map[string]bool
	ctes    map[string][]map[string]any // CommonTableExpr nodes by name
	items   map[string][]map[string]any // FROM items by the name that refers to them
	names   map[string]bool             // column names the statement itself gives
	unnamed bool                        // a FROM item whose implicit name is not modelled
	steps   int                         // work left for one exposes question
}

func newSQLScope(stmt any, allowed map[string]bool) *sqlScope {
	s := &sqlScope{allowed: allowed, ctes: map[string][]map[string]any{}, items: map[string][]map[string]any{}, names: map[string]bool{}}
	s.collect(stmt, nil)
	return s
}

// inCTEScope marks a RangeVar that Postgres resolves to a WITH query. Every
// other RangeVar is a real relation, also when a WITH query shares its name.
const inCTEScope = "flutics:cte"

// collect walks the statement. visible holds the WITH names in scope at n.
func (s *sqlScope) collect(n any, visible map[string]bool) {
	switch v := n.(type) {
	case map[string]any:
		if with, ok := v["withClause"].(map[string]any); ok {
			visible = maps.Clone(visible)
			if visible == nil {
				visible = map[string]bool{}
			}
			ctes, _ := with["ctes"].([]any)
			if with["recursive"] == true { // every name is visible in every query of the list
				for _, c := range ctes {
					visible[str(child(c, "CommonTableExpr")["ctename"])] = true
				}
			}
			for _, c := range ctes { // otherwise only in the queries after it
				s.collect(c, visible)
				visible[str(child(c, "CommonTableExpr")["ctename"])] = true
			}
		}
		for k, c := range v {
			if k == "withClause" {
				continue
			}
			node, _ := c.(map[string]any)
			switch k {
			case "CommonTableExpr":
				name := str(node["ctename"])
				s.ctes[name] = append(s.ctes[name], node)
			case "RangeVar", "RangeSubselect", "RangeFunction", "JoinExpr", "RangeTableFunc", "JsonTable":
				if k == "RangeVar" && visible[str(node["relname"])] {
					node[inCTEScope] = true
				}
				if label := s.label(k, node); label != "" {
					s.items[label] = append(s.items[label], map[string]any{k: node})
				}
				if using := aliasName(node["join_using_alias"]); using != "" { // has the USING columns only
					item := map[string]any{"alias": map[string]any{"colnames": node["usingClause"]}}
					s.items[using] = append(s.items[using], map[string]any{"JoinUsing": item})
				}
			case "ResTarget":
				s.names[str(node["name"])] = true
			case "ColumnDef":
				s.names[str(node["colname"])] = true
			case "colnames", "aliascolnames":
				for _, name := range stringList(c) {
					s.names[name] = true
				}
			}
			s.collect(c, visible)
		}
	case []any:
		for _, c := range v {
			s.collect(c, visible)
		}
	}
}

// label is the name that refers to a FROM item.
func (s *sqlScope) label(kind string, node map[string]any) string {
	if a := aliasName(node["alias"]); a != "" {
		return a
	}
	switch kind {
	case "RangeVar":
		return str(node["relname"])
	case "RangeFunction":
		if fns, _ := node["functions"].([]any); len(fns) > 0 {
			if items, _ := child(fns[0], "List")["items"].([]any); len(items) > 0 {
				if parts := stringList(child(items[0], "FuncCall")["funcname"]); len(parts) > 0 {
					return parts[len(parts)-1]
				}
			}
		}
	case "JoinExpr": // has no name of its own, but its sides do
		return ""
	}
	s.unnamed = true
	return ""
}

// columnExists reports whether label.col is a real column for certain. Names
// can be reused in nested queries, so every item with that label must have it.
func (s *sqlScope) columnExists(label, col string) bool {
	s.steps = 2000
	return s.labelExposes(label, col, 0)
}

func (s *sqlScope) labelExposes(label, col string, depth int) bool {
	if s.unnamed || len(s.items[label]) == 0 {
		return false
	}
	for _, it := range s.items[label] {
		if !s.itemExposes(it, col, depth+1) {
			return false
		}
	}
	return true
}

func (s *sqlScope) itemExposes(item any, col string, depth int) bool {
	if s.steps--; s.steps < 0 || depth > 50 { // recursive CTEs and repeated labels
		return false
	}
	m, _ := item.(map[string]any)
	for kind, c := range m {
		node, _ := c.(map[string]any)
		alias, _ := node["alias"].(map[string]any)
		if cols := stringList(alias["colnames"]); len(cols) > 0 { // renames the columns
			return contains(cols, col)
		}
		switch kind {
		case "RangeVar":
			return s.relationExposes(str(node["relname"]), col, depth)
		case "RangeSubselect":
			return s.selectExposes(child(node["subquery"], "SelectStmt"), col, depth)
		case "RangeTableSample":
			return s.itemExposes(node["relation"], col, depth+1)
		case "JoinExpr":
			return s.itemExposes(node["larg"], col, depth+1) || s.itemExposes(node["rarg"], col, depth+1)
		case "RangeFunction":
			defs, _ := node["coldeflist"].([]any)
			for _, d := range defs {
				if str(child(d, "ColumnDef")["colname"]) == col {
					return true
				}
			}
		}
	}
	return false
}

func (s *sqlScope) relationExposes(rel, col string, depth int) bool {
	for _, cte := range s.ctes[rel] {
		if cols := stringList(cte["aliascolnames"]); len(cols) > 0 {
			if !contains(cols, col) {
				return false
			}
		} else if !s.selectExposes(child(cte["ctequery"], "SelectStmt"), col, depth) {
			return false
		}
	}
	if s.allowed[rel] {
		return s.allowed[rel+"."+col]
	}
	return len(s.ctes[rel]) > 0
}

func (s *sqlScope) selectExposes(sel map[string]any, col string, depth int) bool {
	for {
		left, ok := sel["larg"].(map[string]any) // the first SELECT of a UNION names the columns
		if !ok {
			break
		}
		sel = left
	}
	targets, _ := sel["targetList"].([]any)
	for _, t := range targets {
		rt := child(t, "ResTarget")
		if name := str(rt["name"]); name != "" {
			if name == col {
				return true
			}
			continue
		}
		fields, _ := child(rt["val"], "ColumnRef")["fields"].([]any)
		if len(fields) == 0 {
			continue
		}
		if names := stringList(fields); len(names) == len(fields) {
			if names[len(names)-1] == col {
				return true
			}
			continue
		} else if len(names) == 1 { // label.*
			if s.labelExposes(names[0], col, depth) {
				return true
			}
			continue
		}
		from, _ := sel["fromClause"].([]any) // *
		for _, item := range from {
			if s.itemExposes(item, col, depth+1) {
				return true
			}
		}
	}
	return false
}

// checkField applies the function rules to a name written as a field. label is
// the FROM item in label.name and empty for (value).name.
func (s *sqlScope) checkField(label, name string) error {
	// version() takes no argument, so a field can never call it.
	denied := deniedFunc(name) && name != "version"
	if !denied && (s.allowed[anyFunc] || allowedFuncs[name] || castFuncs[name] || s.allowed[name+"()"]) {
		return nil
	}
	if label != "" && s.columnExists(label, name) {
		return nil
	}
	if denied {
		return fmt.Errorf("function %s() is not allowed, also when written as a field; if %q is a column, write it without the table alias or rename it", name, name)
	}
	if !unlistedFuncs[name] && (label != "" && s.mayHaveColumn(label, name) || label == "" && s.isRecordField(name)) {
		return nil
	}
	return fmt.Errorf("%q is not a known column here, and Postgres would call it as a function; if it is a column, write it without the table alias or rename it", name)
}

// mayHaveColumn reports whether some item behind label has the column, or has
// columns that are not known here. Enough only for names that are no function.
func (s *sqlScope) mayHaveColumn(label, col string) bool {
	for _, it := range s.items[label] {
		rv := child(it, "RangeVar")
		rel := str(rv["relname"])
		alias, _ := rv["alias"].(map[string]any)
		if rel == "" || len(s.ctes[rel]) > 0 || alias["colnames"] != nil || !s.allowed[rel+".*"] || s.allowed[rel+"."+col] {
			return true
		}
	}
	return s.unnamed
}

var recordFieldRe = regexp.MustCompile(`^(key|value|ordinality|word|ndoc|nentry|lexeme|positions|weights|f\d+)$`)

// isRecordField accepts the fields of built-in records and every column name
// the app or the statement declares.
func (s *sqlScope) isRecordField(name string) bool {
	if recordFieldRe.MatchString(name) || s.names[name] {
		return true
	}
	for k := range s.allowed {
		if strings.HasSuffix(k, "."+name) {
			return true
		}
	}
	return false
}

func str(v any) string { s, _ := v.(string); return s }

// child returns n[kind] as a node; nil maps read as empty.
func child(n any, kind string) map[string]any {
	m, _ := n.(map[string]any)
	c, _ := m[kind].(map[string]any)
	return c
}

func aliasName(alias any) string { m, _ := alias.(map[string]any); return str(m["aliasname"]) }

// stringList returns the String entries of a node list.
func stringList(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, e := range list {
		if m, ok := e.(map[string]any); ok && m["String"] != nil {
			out = append(out, str(child(e, "String")["sval"]))
		}
	}
	return out
}
