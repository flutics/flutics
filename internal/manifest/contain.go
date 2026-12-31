package manifest

import (
	"fmt"
	"strings"
)

// ExecSchema holds one set of runner functions per app role. Only the server's
// role may use the schema, so app SQL can neither call nor replace a runner.
const ExecSchema = "flutics_exec"

// Runner is a SECURITY DEFINER function owned by an app role. Postgres refuses
// every role change inside one, so the SQL it runs, and any trigger, default or
// policy that SQL reaches, cannot get back to the server's role.
type Runner struct {
	Name, Args, Returns, Body string
}

// Runners returns the functions that run SQL as role: _q returns its rows, _n
// the affected row count, and _d opens a cursor so the columns can be described.
func Runners(role string) [3]Runner {
	const args = "path pg_catalog.text, sql pg_catalog.text, p pg_catalog.text[]"
	const path = "perform pg_catalog.set_config('search_path', path, true); "
	return [3]Runner{
		{role + "_q", args, "setof pg_catalog.record", "begin " + path + "return query execute sql using p; end"},
		{role + "_n", args, "pg_catalog.int8", "declare n pg_catalog.int8; begin " + path + "execute sql using p; get diagnostics n = row_count; return n; end"},
		{role + "_d", args, "pg_catalog.text", "declare c pg_catalog.refcursor; begin " + path + "open c no scroll for execute sql using p; return c; end"},
	}
}

// RunnerSQL renders the statements that (re)create a role's runners. They run
// in one transaction as server, the role that will call them.
func RunnerSQL(role, server string) []string {
	R, X := q(role), q(ExecSchema)
	out := []string{}
	for _, r := range Runners(role) { // the schema owner may drop a function someone else owns
		out = append(out, fmt.Sprintf("drop function if exists %s.%s(pg_catalog.text, pg_catalog.text, pg_catalog.text[])", X, q(r.Name)))
	}
	out = append(out, fmt.Sprintf("grant usage, create on schema %s to %s", X, R), "set local role "+R)
	for _, r := range Runners(role) {
		F := X + "." + q(r.Name)
		out = append(out,
			fmt.Sprintf("create function %s(%s) returns %s language plpgsql security definer as %s", F, r.Args, r.Returns, QuoteLiteral(r.Body)),
			fmt.Sprintf("revoke all on function %s from public", F),
			fmt.Sprintf("grant execute on function %s to %s", F, q(server)))
	}
	return append(out, "reset role", fmt.Sprintf("revoke usage, create on schema %s from %s", X, R))
}

// RunnerParams rewrites $n to the n-th element of the one text array a runner
// passes on. A parameter is always text there: SQL that needs another type
// must cast it.
func RunnerParams(sql string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(sql); {
		end, err := skipQuoted(sql, i)
		if err != nil {
			return "", err
		}
		if end > i {
			b.WriteString(sql[i:end])
			i = end
			continue
		}
		j := i + 1
		for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
			j++
		}
		if sql[i] == '$' && j > i+1 && (i == 0 || !isIdentChar(sql[i-1])) {
			fmt.Fprintf(&b, "($1::pg_catalog.text[])[%s]", sql[i+1:j])
			i = j
			continue
		}
		b.WriteByte(sql[i])
		i++
	}
	return b.String(), nil
}
