package manifest

import (
	"encoding/json"
	"fmt"
	"strings"

	pg_query "github.com/pganalyze/pg_query_go/v6"
)

// Rewritten is a query with :name placeholders converted to typed positional parameters.
type Rewritten struct {
	SQL   string
	Names []string // parameter order ($1 = Names[0])
}

// skipQuoted returns the end of the string, quoted identifier, comment or
// dollar-quoted body that starts at i, or i when none does.
func skipQuoted(sql string, i int) (int, error) {
	n, c := len(sql), sql[i]
	switch {
	case c == '\'':
		escapes := i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E') && (i == 1 || !isIdentChar(sql[i-2]))
		for j := i + 1; j < n; j++ {
			if escapes && sql[j] == '\\' {
				j++
				continue
			}
			if sql[j] == '\'' {
				if j+1 < n && sql[j+1] == '\'' {
					j++
					continue
				}
				return j + 1, nil
			}
		}
		return i, fmt.Errorf("unterminated string literal")
	case c == '"':
		j := strings.IndexByte(sql[i+1:], '"')
		if j < 0 {
			return i, fmt.Errorf("unterminated quoted identifier")
		}
		return i + j + 2, nil
	case c == '-' && i+1 < n && sql[i+1] == '-':
		if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
			return i + j, nil
		}
		return n, nil
	case c == '/' && i+1 < n && sql[i+1] == '*':
		j := strings.Index(sql[i+2:], "*/")
		if j < 0 {
			return i, fmt.Errorf("unterminated comment")
		}
		return i + j + 4, nil
	case c == '$' && i+1 < n && (sql[i+1] == '$' || isIdentStart(sql[i+1])):
		j := i + 1
		for j < n && sql[j] != '$' && isIdentChar(sql[j]) {
			j++
		}
		if j == n || sql[j] != '$' {
			return i, nil
		}
		tag := sql[i : j+1]
		end := strings.Index(sql[j+1:], tag)
		if end < 0 {
			return i, fmt.Errorf("unterminated dollar-quoted string")
		}
		return j + 1 + end + len(tag), nil
	}
	return i, nil
}

// RewritePlaceholders converts :name placeholders into ($n::text)::<type> parameters.
// Strings, quoted identifiers, dollar-quoted bodies, comments and :: casts are left alone.
// typeOf returns the Postgres type for an argument name ("" if unknown).
func RewritePlaceholders(sql string, typeOf func(string) string) (Rewritten, error) {
	var b strings.Builder
	idx := map[string]int{}
	names := []string{}
	n := len(sql)
	i := 0
	for i < n {
		end, err := skipQuoted(sql, i)
		if err != nil {
			return Rewritten{}, err
		}
		if end > i {
			b.WriteString(sql[i:end])
			i = end
			continue
		}
		c := sql[i]
		switch {
		case c == ':' && i+1 < n && sql[i+1] == ':':
			b.WriteString("::")
			i += 2
		case c == ':' && i+1 < n && isIdentStart(sql[i+1]):
			j := i + 1
			for j < n && isIdentChar(sql[j]) {
				j++
			}
			name := sql[i+1 : j]
			k, ok := idx[name]
			if !ok {
				names = append(names, name)
				k = len(names)
				idx[name] = k
			}
			t := typeOf(name)
			if t == "" {
				t = "text"
			}
			fmt.Fprintf(&b, "($%d::text)::%s", k, t)
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return Rewritten{SQL: b.String(), Names: names}, nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// Functions that must never appear in app SQL (privilege, file system, session state).
var deniedFuncPrefixes = []string{"pg_", "lo_", "dblink", "set_config", "query_to_xml", "table_to_xml", "cursor_to_xml",
	"schema_to_xml", "database_to_xml", "txid_", "current_setting", "inet_server", "inet_client", "version",
	// Sequence functions mutate state and catalog introspection leaks the app's
	// own session/SQL, so neither belongs in a read-only SELECT.
	"nextval", "setval", "currval", "lastval", "current_query", "current_database", "current_schema",
	// Some built-ins take SQL text and would let apps bypass the SELECT checker.
	"ts_stat", "ts_rewrite", "crosstab", "connectby", "xpath_table"}

// CheckSelect verifies that sql (already rewritten with $n parameters) is a single
// read-only SELECT that only references allowed relations (app tables, imported
// views and the flutics_users / flutics_groups / flutics_group_members views). It
// rejects DDL, DML, multi-statements, locking clauses, schema-qualified names and
// dangerous functions.
func CheckSelect(sql string, allowed map[string]bool) error {
	return checkSelect(sql, allowed, false)
}

// CheckAssertSelect is like CheckSelect but allows SELECT … FOR UPDATE/SHARE.
func CheckAssertSelect(sql string, allowed map[string]bool) error {
	return checkSelect(sql, allowed, true)
}

func checkSelect(sql string, allowed map[string]bool, allowLock bool) error {
	res, err := pg_query.ParseToJSON(sql)
	if err != nil {
		return fmt.Errorf("SQL parse error: %v", err)
	}
	var tree struct {
		Stmts []struct {
			Stmt map[string]any `json:"stmt"`
		} `json:"stmts"`
	}
	if err := json.Unmarshal([]byte(res), &tree); err != nil {
		return err
	}
	if len(tree.Stmts) != 1 {
		return fmt.Errorf("exactly one statement is allowed, found %d", len(tree.Stmts))
	}
	stmt := tree.Stmts[0].Stmt
	if _, ok := stmt["SelectStmt"]; !ok {
		for k := range stmt {
			return fmt.Errorf("only SELECT statements are allowed (found %s)", strings.TrimSuffix(k, "Stmt"))
		}
	}
	return walkCheck(stmt, newSQLScope(stmt, allowed), allowLock)
}

// CheckExpr validates an RLS policy expression in the context of a table.
func CheckExpr(expr string, table string, allowed map[string]bool) error {
	if strings.Contains(expr, ";") {
		return fmt.Errorf("semicolons are not allowed in expressions")
	}
	return checkSelect(fmt.Sprintf("select 1 from %s where (%s)", quoteIdent(table), expr), allowed, false)
}

var deniedNodes = map[string]string{
	"InsertStmt": "INSERT", "UpdateStmt": "UPDATE", "DeleteStmt": "DELETE", "MergeStmt": "MERGE",
	"LockingClause": "FOR UPDATE/SHARE", "intoClause": "SELECT INTO", "CopyStmt": "COPY",
}

// deniedValueFuncs rejects the parenthesis-free SQL-standard forms that parse as
// SQLValueFunction nodes rather than FuncCall, so the deny-list prefix match
// cannot see them.
var deniedValueFuncs = map[string]string{
	"SVFOP_CURRENT_SCHEMA":  "current_schema",
	"SVFOP_CURRENT_CATALOG": "current_catalog",
}

func deniedFunc(fn string) bool {
	for _, p := range deniedFuncPrefixes {
		if strings.HasPrefix(fn, p) {
			return true
		}
	}
	return false
}

func walkCheck(n any, scope *sqlScope, allowLock bool) error {
	allowed := scope.allowed
	switch v := n.(type) {
	case map[string]any:
		for k, child := range v {
			if what, bad := deniedNodes[k]; bad {
				if k == "LockingClause" && allowLock {
					continue
				}
				return fmt.Errorf("%s is not allowed in queries", what)
			}
			switch k {
			case "RangeVar":
				rv, _ := child.(map[string]any)
				if s, _ := rv["schemaname"].(string); s != "" {
					return fmt.Errorf("schema-qualified table %q is not allowed; reference tables by name", s+"."+fmt.Sprint(rv["relname"]))
				}
				if c, _ := rv["catalogname"].(string); c != "" {
					return fmt.Errorf("catalog-qualified names are not allowed")
				}
				rel, _ := rv["relname"].(string)
				if (!allowed[rel] || strings.HasSuffix(rel, "()") || strings.Contains(rel, ".")) && rv[inCTEScope] != true { // "name()" keys are functions, "table.column" keys are columns
					return fmt.Errorf("unknown table %q (only this app's tables, imported views and the flutics_users / flutics_groups / flutics_group_members views are visible)", rel)
				}
			case "FuncCall":
				fc, _ := child.(map[string]any)
				parts := stringList(fc["funcname"])
				if len(parts) > 1 && parts[0] != "flutics_rt" && parts[0] != "pg_catalog" {
					return fmt.Errorf("schema-qualified function %q is not allowed", strings.Join(parts, "."))
				}
				fn := strings.ToLower(parts[len(parts)-1])
				if deniedFunc(fn) {
					return fmt.Errorf("function %s() is not allowed", fn)
				}
				if !allowedFuncs[fn] && !allowed[fn+"()"] && !allowed[anyFunc] {
					return fmt.Errorf("function %s() is not known; use a standard Postgres function or create it in this app's table hooks", fn)
				}
			case "ColumnRef":
				ref, _ := child.(map[string]any)
				if parts := stringList(ref["fields"]); len(parts) == 2 {
					if err := scope.checkField(parts[0], parts[1]); err != nil {
						return err
					}
				} else if len(parts) > 2 {
					if err := scope.checkField("", parts[len(parts)-1]); err != nil {
						return err
					}
				}
			case "A_Indirection":
				ind, _ := child.(map[string]any)
				for _, name := range stringList(ind["indirection"]) {
					if err := scope.checkField("", name); err != nil {
						return err
					}
				}
			case "SQLValueFunction":
				svf, _ := child.(map[string]any)
				if op, _ := svf["op"].(string); op != "" {
					if name, bad := deniedValueFuncs[op]; bad {
						return fmt.Errorf("%s is not allowed", name)
					}
				}
			}
			if err := walkCheck(child, scope, allowLock); err != nil {
				return err
			}
		}
	case []any:
		for _, c := range v {
			if err := walkCheck(c, scope, allowLock); err != nil {
				return err
			}
		}
	}
	return nil
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// QuoteIdent quotes a SQL identifier.
func QuoteIdent(s string) string { return quoteIdent(s) }

// QuoteLiteral quotes a SQL string literal.
func QuoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
