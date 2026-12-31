package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var renameColumnRE = regexp.MustCompile(`(?i)rename\s+column\s+([a-z_][a-z0-9_]*)\s+to\s+([a-z_][a-z0-9_]*)`)

// Step is one migration step. Destructive steps need --force.
type Step struct {
	Op          string   `json:"op"`
	Target      string   `json:"target"`
	Destructive bool     `json:"destructive,omitempty"`
	Note        string   `json:"note,omitempty"`
	SQL         []string `json:"sql"`
}

// Plan is the migration plan from the live manifest to a new one.
type Plan struct {
	Steps       []Step   `json:"steps"`
	Destructive bool     `json:"destructive"`
	Notes       []string `json:"notes,omitempty"`
}

// Names of the database objects that belong to an app.
type Names struct {
	Schema       string // app_{id}
	ExportSchema string // exports_app_{id}
	Role         string // app_{id}_rt
	Owner        string // app_{id}_own
	WorkspaceID  string
}

func (p *Plan) add(s Step) {
	if s.Destructive {
		p.Destructive = true
	}
	p.Steps = append(p.Steps, s)
}

// Summary returns human-readable lines for CLI output.
// RepairSteps returns idempotent migration steps that restore per-app Postgres
// roles, RLS policies, table grants, and export-view ownership from the live
// manifest (for example after pg_restore into a fresh cluster).
func RepairSteps(m *Manifest, n Names) []Step {
	p := BuildPlan(m, m, n)
	var out []Step
	for _, s := range p.Steps {
		switch s.Op {
		case "setup", "policies", "grants":
			out = append(out, s)
		}
	}
	X, R := q(n.ExportSchema), q(n.Role)
	for _, e := range m.AllExports() {
		if e.Kind != "view" {
			continue
		}
		V := X + "." + q(e.Name)
		out = append(out, Step{
			Op:     "repair_export_view",
			Target: e.Name,
			SQL: []string{
				fmt.Sprintf("grant usage on schema %s to %s", X, R),
				// ALTER VIEW ownership needs the view owner, which a cell migrator does not inherit.
				"set local role " + R,
				fmt.Sprintf("alter view %s owner to %s", V, R),
				"reset role",
			},
		})
	}
	return out
}

func (p *Plan) Summary() []string {
	out := []string{}
	for _, s := range p.Steps {
		switch s.Op { // run on every publish and change no app data
		case "setup", "policies", "grants", "ensure_export_view", "no_force_rls", "platform_columns", "soft_delete":
			continue
		}
		line := s.Op + " " + s.Target
		if s.Destructive {
			line = "DESTRUCTIVE " + line
		}
		if s.Note != "" {
			line += " (" + s.Note + ")"
		}
		out = append(out, line)
	}
	return out
}

func q(s string) string { return QuoteIdent(s) }

func trunc63(s string) string {
	if len(s) > 63 {
		return s[:63]
	}
	return s
}

func ensureOwnerName(n *Names) string {
	if n.Owner == "" {
		n.Owner = n.Schema + "_own"
	}
	return n.Owner
}

// EnsureOwner sets Owner when empty.
func (n *Names) EnsureOwner() { ensureOwnerName(n) }

// GrantInherit makes the server role a member of role that also holds its
// privileges, even where the server role is NOINHERIT (hosted cells).
func GrantInherit(role string) string {
	return fmt.Sprintf(`do $$ begin execute format('grant %%I to current_user', %s) || case when current_setting('server_version_num')::int >= 160000 then ' with inherit true, set true' else '' end; end $$`, QuoteLiteral(role))
}

func ownerRoleBootstrapSQL(n Names) []string {
	O := q(ensureOwnerName(&n))
	S := q(n.Schema)
	return []string{
		fmt.Sprintf("do $$ begin if not exists (select 1 from pg_roles where rolname = %s) then create role %s nologin noinherit; end if; end $$", QuoteLiteral(n.Owner), O),
		GrantInherit(n.Owner),
		fmt.Sprintf("grant usage, create on schema %s to %s", S, O),
		fmt.Sprintf("grant usage on schema flutics_rt to %s", O),
	}
}

func ownerRehomeSQL(n Names) []string {
	O := q(ensureOwnerName(&n))
	S := q(n.Schema)
	sch := QuoteLiteral(n.Schema)
	return []string{
		fmt.Sprintf("grant select on %s.flutics_users, %s.flutics_groups, %s.flutics_group_members to %s", S, S, S, O),
		fmt.Sprintf(`do $flutics_own$ declare sch text := %s; own name := %s; rec record; oid_own oid := (select oid from pg_roles where rolname = own);
begin
  for rec in select c.relkind, format('%%I.%%I', n.nspname, c.relname) obj from pg_class c join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = sch and c.relowner <> oid_own and c.relname not in ('flutics_users','flutics_groups','flutics_group_members')
      and (c.relkind <> 'S' or not exists (select 1 from pg_depend d where d.objid = c.oid and d.deptype = 'a' and d.classid = 'pg_class'::regclass))
  loop
    if rec.relkind in ('r','p') then execute 'alter table '||rec.obj||' owner to '||quote_ident(own);
    elsif rec.relkind = 'S' then execute 'alter sequence '||rec.obj||' owner to '||quote_ident(own);
    elsif rec.relkind = 'v' then execute 'alter view '||rec.obj||' owner to '||quote_ident(own);
    elsif rec.relkind = 'm' then execute 'alter materialized view '||rec.obj||' owner to '||quote_ident(own);
    end if;
  end loop;
  for rec in select p.oid::regprocedure::text sig from pg_proc p join pg_namespace n on n.oid = p.pronamespace
    where n.nspname = sch and p.proowner <> oid_own
  loop execute 'alter routine '||rec.sig||' owner to '||quote_ident(own); end loop;
  for rec in select format('%%I.%%I', n.nspname, t.typname) obj from pg_type t join pg_namespace n on n.oid = t.typnamespace
    where n.nspname = sch and t.typtype in ('c','d','e','r') and t.typowner <> oid_own and not exists (select 1 from pg_class c where c.reltype = t.oid and c.relkind <> 'c')
  loop execute 'alter type '||rec.obj||' owner to '||quote_ident(own); end loop;
end $flutics_own$`, sch, QuoteLiteral(n.Owner)),
		fmt.Sprintf(`do $$ declare r record; sch text := %s; begin
  for r in select p.oid::regprocedure sig from pg_proc p join pg_namespace n on n.oid = p.pronamespace
    where n.nspname = 'flutics_rt' and coalesce(p.prosrc, '') like '%%'||sch||'%%'
  loop execute 'drop function '||r.sig; end loop; end $$`, sch),
	}
}

// OwnerSQL moves everything in an app's schema to the app's owner role, which it
// creates when missing. The server's role runs it.
func OwnerSQL(n Names) []string {
	return append(ownerRoleBootstrapSQL(n), ownerRehomeSQL(n)...)
}

// BuildPlan diffs old (nil for a new app) against next and renders DDL.
func BuildPlan(old, next *Manifest, n Names) *Plan {
	p := &Plan{Steps: []Step{}}
	ensureOwnerName(&n)
	S, X, R := q(n.Schema), q(n.ExportSchema), q(n.Role)
	setup := []string{
		"create schema if not exists " + S,
		"create schema if not exists " + X,
		fmt.Sprintf("do $$ begin if not exists (select 1 from pg_roles where rolname = %s) then create role %s nologin; end if; end $$", QuoteLiteral(n.Role), R),
		fmt.Sprintf("grant %s to current_user", R),
	}
	setup = append(setup, ownerRoleBootstrapSQL(n)...)
	setup = append(setup,
		fmt.Sprintf("grant usage on schema %s, %s, flutics_rt to %s", S, X, R),
		fmt.Sprintf("create or replace view %s.flutics_users as select u.id, u.name, u.email from flutics.users u join flutics.workspace_members m on m.user_id = u.id where m.workspace_id = %s::uuid and u.status = 'active'", S, QuoteLiteral(n.WorkspaceID)),
		fmt.Sprintf("grant select on %s.flutics_users to %s", S, R),
		fmt.Sprintf("create or replace view %s.flutics_groups as select g.id, g.name, g.slug, g.description from flutics.groups g where g.workspace_id = %s::uuid", S, QuoteLiteral(n.WorkspaceID)),
		fmt.Sprintf("grant select on %s.flutics_groups to %s", S, R),
		// Require workspace membership like flutics_users does: a user removed from
		// the workspace must not stay visible through a group they still belong to.
		fmt.Sprintf("create or replace view %s.flutics_group_members as select gm.group_id, gm.user_id, u.email, u.name from flutics.group_members gm join flutics.groups g on g.id = gm.group_id join flutics.users u on u.id = gm.user_id join flutics.workspace_members m on m.user_id = u.id and m.workspace_id = g.workspace_id where g.workspace_id = %s::uuid and u.status = 'active'", S, QuoteLiteral(n.WorkspaceID)),
		fmt.Sprintf("grant select on %s.flutics_group_members to %s", S, R),
	)
	setup = append(setup, ownerRehomeSQL(n)...)
	op := "setup"
	if old == nil {
		op = "setup"
	}
	p.add(Step{Op: op, Target: n.Schema, SQL: setup})
	oldTables := map[string]*Table{}
	if old != nil {
		for _, t := range old.Tables {
			oldTables[t.Name] = t
		}
	}
	oldExports := map[string]*Export{}
	if old != nil {
		for _, e := range old.AllExports() {
			if e.Kind == "view" {
				oldExports[e.Name] = e
			}
		}
	}
	newExports := map[string]*Export{}
	for _, e := range next.AllExports() {
		if e.Kind == "view" {
			newExports[e.Name] = e
		}
	}
	// Existing tables were published with FORCE RLS. Migration DML runs as
	// their owner, so remove FORCE before any per-table migration steps.
	if old != nil {
		noForce := []string{}
		for _, t := range old.Tables {
			noForce = append(noForce, fmt.Sprintf("alter table if exists %s.%s no force row level security", S, q(t.Name)))
		}
		if len(noForce) > 0 {
			p.add(Step{Op: "no_force_rls", Target: n.Schema, SQL: noForce})
		}
	}

	exportDropAt := len(p.Steps)       // export view drops go before any table change
	renamedFrom := map[string]string{} // old table name -> new table name (pending renames only)
	for _, t := range next.Tables {
		if t.RenameFrom != "" && oldTables[t.Name] == nil && oldTables[t.RenameFrom] != nil {
			renamedFrom[t.RenameFrom] = t.Name
		}
	}
	ordered, deferFK := topoTables(next.Tables)
	freshPublish := old == nil
	var pendingHooks []*Table
	for _, t := range ordered {
		if t.RenameFrom != "" {
			if oldTables[t.Name] != nil {
				diffTable(p, oldTables[t.Name], t, n)
				continue
			}
			if old == nil || oldTables[t.RenameFrom] == nil {
				p.add(Step{Op: "create_table", Target: t.Name, SQL: createTableSQL(t, n, deferFK[t.Name])})
				queueTableHooks(freshPublish, &pendingHooks, t, p, n)
				addDeferredForeignKeys(p, t.Name, deferFK, ordered, next, n)
				continue
			}
			sqls := []string{fmt.Sprintf("alter table %s.%s rename to %s", S, q(t.RenameFrom), q(t.Name)),
				fmt.Sprintf("drop trigger if exists %s on %s.%s", q(trunc63(t.RenameFrom+"_soft_delete")), S, q(t.Name))}
			otRen := oldTables[t.RenameFrom]
			if otRen != nil {
				for _, c := range otRen.Columns {
					if t.Column(c.Name) == nil {
						continue
					}
					nc := t.Column(c.Name)
					if checkExpr(c) != checkExpr(nc) {
						sqls = append(sqls, fmt.Sprintf("alter table %s.%s drop constraint if exists %s", S, q(t.Name), checkName(t.RenameFrom, c.Name)))
					}
				}
			}
			for _, stmt := range t.Migrate {
				sqls = append(sqls, strings.ReplaceAll(stmt, "{schema}", S))
			}
			if otRen != nil {
				for _, c := range otRen.Columns {
					if t.Column(c.Name) == nil {
						continue
					}
					nc := t.Column(c.Name)
					if oce, nce := checkExpr(c), checkExpr(nc); oce != "" && nce != "" && oce == nce {
						oldChk, newChk := checkName(t.RenameFrom, c.Name), checkName(t.Name, c.Name)
						if oldChk != newChk {
							sqls = append(sqls, fmt.Sprintf("alter table %s.%s rename constraint %s to %s", S, q(t.Name), oldChk, newChk))
						}
					}
					if c.Unique || nc.Unique {
						oldU, newU := uniqueName(t.RenameFrom, c.Name), uniqueName(t.Name, c.Name)
						if oldU != newU {
							sqls = append(sqls, fmt.Sprintf("alter index %s.%s rename to %s", S, oldU, newU))
						}
					}
				}
			}
			p.add(Step{Op: "rename_table", Target: t.RenameFrom + " -> " + t.Name, SQL: sqls})
			ot := tableAfterMigrateRenames(oldTables[t.RenameFrom], t.Migrate)
			oldTables[t.Name] = ot
			diffTableAddColumns(p, ot, t, n)
			if len(t.PostMigrate) > 0 {
				post := []string{}
				for _, stmt := range t.PostMigrate {
					post = append(post, strings.ReplaceAll(stmt, "{schema}", S))
				}
				p.add(Step{Op: "migrate_data", Target: t.Name, SQL: post})
			}
			diffTableAlterColumns(p, ot, t, n)
			diffTableDropRemoved(p, ot, t, n)
			continue
		}
		ot := oldTables[t.Name]
		if ot == nil {
			p.add(Step{Op: "create_table", Target: t.Name, SQL: createTableSQL(t, n, deferFK[t.Name])})
			queueTableHooks(freshPublish, &pendingHooks, t, p, n)
			addDeferredForeignKeys(p, t.Name, deferFK, ordered, next, n)
			continue
		}
		diffTable(p, ot, t, n)
	}
	for _, t := range pendingHooks {
		addTableHooks(p, t, n, "post_import_hooks")
	}
	if old != nil {
		for _, ot := range old.Tables {
			if next.Table(ot.Name) == nil && renamedFrom[ot.Name] == "" {
				p.add(Step{Op: "drop_table", Target: ot.Name, Destructive: true, Note: "all rows are deleted",
					SQL: []string{fmt.Sprintf("drop table if exists %s.%s cascade", S, q(ot.Name))}})
			}
		}
	}
	// Archived rows: the app tables carry the metadata columns, and a BEFORE
	// DELETE trigger turns a delete into an archive. Authorization is the DELETE
	// policy; the trigger only decides whether the row is removed or kept.
	if old != nil {
		pc := []string{}
		for _, t := range next.Tables {
			T := S + "." + q(t.Name)
			pc = append(pc,
				fmt.Sprintf("alter table %s add column if not exists updated_by uuid", T),
				fmt.Sprintf("alter table %s add column if not exists deleted_at timestamptz", T),
				fmt.Sprintf("alter table %s add column if not exists deleted_by uuid", T))
		}
		if len(pc) > 0 {
			p.add(Step{Op: "platform_columns", Target: n.Schema, SQL: pc})
		}
	}
	sd := []string{fmt.Sprintf(`create or replace function %s.soft_delete() returns trigger
  language plpgsql security definer set search_path = pg_catalog as $fn$
begin
  if old.deleted_at is not null then
    return old; -- already archived: let the system purge through
  end if;
  execute format('update %%I.%%I set deleted_at = now(), deleted_by = flutics_rt.current_user_id() where id = $1', tg_table_schema, tg_table_name) using old.id;
  return null; -- cancel the physical delete
end $fn$`, S)}
	for _, t := range next.Tables {
		Tbl := S + "." + q(t.Name)
		trg := q(trunc63(t.Name + "_soft_delete"))
		sd = append(sd,
			fmt.Sprintf("drop trigger if exists %s on %s", trg, Tbl),
			fmt.Sprintf("create trigger %s before delete on %s for each row execute function %s.soft_delete()", trg, Tbl, S),
			fmt.Sprintf("create index if not exists %s on %s (deleted_at) where deleted_at is not null", indexName(t.Name, []string{"deleted_at"}), Tbl))
		for _, c := range t.Columns {
			if c.Unique {
				sd = append(sd,
					fmt.Sprintf(`do $migration$ declare idx record; begin
  for idx in
    select ci.relname as index_name, con.conname as constraint_name
    from pg_index i
    join pg_class ti on ti.oid = i.indrelid
    join pg_namespace ns on ns.oid = ti.relnamespace
    join pg_class ci on ci.oid = i.indexrelid
    left join pg_constraint con on con.conindid = i.indexrelid and con.contype = 'u'
    where ns.nspname = %s and ti.relname = %s and i.indisunique
      and i.indpred is null and i.indnkeyatts = 1
      and i.indkey[0] = (select attnum from pg_attribute where attrelid = ti.oid and attname = %s and not attisdropped)
  loop
    if idx.constraint_name is not null then
      execute format('alter table %%I.%%I drop constraint %%I', %s, %s, idx.constraint_name);
    else
      execute format('drop index %%I.%%I', %s, idx.index_name);
    end if;
  end loop;
end $migration$`, QuoteLiteral(n.Schema), QuoteLiteral(t.Name), QuoteLiteral(c.Name), QuoteLiteral(n.Schema), QuoteLiteral(t.Name), QuoteLiteral(n.Schema)),
					uniqueIndexSQL(Tbl, t.Name, c.Name))
			}
		}
	}
	p.add(Step{Op: "soft_delete", Target: n.Schema, SQL: sd})
	// RLS policies are re-rendered on every publish.
	pol := []string{}
	for _, t := range next.Tables {
		T := S + "." + q(t.Name)
		for _, opn := range []string{"select", "insert", "update", "delete"} {
			pol = append(pol, fmt.Sprintf("drop policy if exists flutics_%s on %s", opn, T))
		}
		pol = append(pol, fmt.Sprintf("drop policy if exists flutics_soft_delete on %s", T))
		if t.RLS.Select != "" {
			// Archived rows live in the table but are not readable by the app.
			pol = append(pol, fmt.Sprintf("create policy flutics_select on %s for select using ((%s) and deleted_at is null)", T, t.RLS.Select))
		}
		if t.RLS.Insert != "" {
			pol = append(pol, fmt.Sprintf("create policy flutics_insert on %s for insert with check (%s)", T, t.RLS.Insert))
		}
		if t.RLS.Update != "" {
			pol = append(pol, fmt.Sprintf("create policy flutics_update on %s for update using (%s) with check (%s)", T, t.RLS.Update, t.RLS.Update))
		}
		if t.RLS.Delete != "" {
			// The DELETE policy is the real authorization for a delete. Excluding
			// archived rows keeps them system-only: an app can never hard-delete
			// what it already archived.
			pol = append(pol, fmt.Sprintf("create policy flutics_delete on %s for delete using ((%s) and deleted_at is null)", T, t.RLS.Delete))
		}
		// Restrictive on top of whatever the update policy allows: only the
		// soft-delete trigger (security definer) may set the stamp. An app role
		// that tries to set deleted_at itself violates this.
		pol = append(pol, fmt.Sprintf("create policy flutics_soft_delete on %s as restrictive for update using (deleted_at is null) with check (deleted_at is null)", T))
		if ot := oldTables[t.Name]; ot != nil && ot.RLS != t.RLS {
			p.Notes = append(p.Notes, fmt.Sprintf("RLS policies on %s changed; review before publishing", t.Name))
		}
	}
	if len(pol) > 0 {
		p.add(Step{Op: "policies", Target: n.Schema, SQL: pol})
	}
	grants := []string{}
	for _, t := range next.Tables {
		grants = append(grants, fmt.Sprintf("grant select, insert, update, delete on %s.%s to %s", S, q(t.Name), R))
	}
	if len(grants) > 0 {
		p.add(Step{Op: "grants", Target: n.Role, SQL: grants})
	}
	// Export views are only dropped when Postgres requires it: never with CASCADE,
	// so a view another app's view depends on fails the publish instead.
	reshaped := []*regexp.Regexp{}
	for _, st := range p.Steps {
		switch st.Op {
		case "drop_table", "drop_column", "alter_column_type", "rename_table":
			table, _, _ := strings.Cut(st.Target, " ")
			table, _, _ = strings.Cut(table, ".")
			reshaped = append(reshaped, regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(table)+`\b`))
		}
	}
	// Export views: contract enforced by casting each declared column.
	drops := []Step{}
	names := []string{}
	for name := range newExports {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		e := newExports[name]
		cols := []string{}
		for _, c := range e.Columns {
			pt, _ := PGType(c.Type)
			cols = append(cols, fmt.Sprintf("s.%s::%s as %s", q(c.Name), pt, q(c.Name)))
		}
		oe := oldExports[name]
		changed := oe != nil && !exportSameContract(oe, e)
		release := oe != nil && (changed || slices.ContainsFunc(reshaped, func(r *regexp.Regexp) bool { return r.MatchString(oe.SQL) }))
		V := X + "." + q(name)
		if release {
			drops = append(drops, Step{Op: "release_export_view", Target: name, SQL: []string{"drop view if exists " + V}, Note: "recreated below"})
		}
		sqls := []string{
			fmt.Sprintf("grant create on schema %s to %s", X, R),
			// Replacing a view needs its ownership, which a cell migrator does not inherit.
			"set local role " + R,
			fmt.Sprintf("create or replace view %s as select %s from (%s) as s", V, strings.Join(cols, ", "), e.SQL),
			"reset role",
			fmt.Sprintf("revoke create on schema %s from %s", X, R),
		}
		st := Step{Op: "create_export_view", Target: name, SQL: sqls}
		if oe != nil {
			st.Op = "replace_export_view"
			if !release && oe.SQL == e.SQL {
				st.Op = "ensure_export_view" // DDL runs only if the view is missing
			}
			if changed {
				st.Destructive = true
				st.Note = "export contract changed; publish a new version (e.g. " + NextVersionName(name) + ") instead"
			}
		}
		p.add(st)
	}
	removed := []string{}
	for name := range oldExports {
		if newExports[name] == nil {
			removed = append(removed, name)
		}
	}
	sort.Strings(removed)
	for _, name := range removed {
		st := Step{Op: "drop_export_view", Target: name, Destructive: true, Note: "importing apps lose access",
			SQL: []string{fmt.Sprintf("drop view if exists %s.%s", X, q(name))}}
		drops = append(drops, st)
		p.Destructive = true
	}
	p.Steps = slices.Insert(p.Steps, exportDropAt, drops...)
	return p
}

func NextVersionName(n string) string {
	i := strings.LastIndex(n, "_v")
	if i < 0 {
		return n + "_v2"
	}
	var v int
	fmt.Sscanf(n[i+2:], "%d", &v)
	return fmt.Sprintf("%s_v%d", n[:i], v+1)
}

func sameContract(a, b []*Column) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		pa, _ := PGType(a[i].Type)
		pb, _ := PGType(b[i].Type)
		if a[i].Name != b[i].Name || pa != pb {
			return false
		}
	}
	return true
}

func exportArchivesFilter(sql string) bool {
	return strings.Contains(strings.ToLower(sql), "deleted_at is null")
}

func exportSameContract(a, b *Export) bool {
	if !sameContract(a.Columns, b.Columns) {
		return false
	}
	return exportArchivesFilter(a.SQL) == exportArchivesFilter(b.SQL)
}

func topoTables(ts []*Table) ([]*Table, map[string][]string) {
	byName := map[string]*Table{}
	for _, t := range ts {
		byName[t.Name] = t
	}
	out := []*Table{}
	seen := map[string]int{}
	deferFK := map[string][]string{}
	var visit func(t *Table)
	visit = func(t *Table) {
		if seen[t.Name] == 2 {
			return
		}
		if seen[t.Name] == 1 {
			return
		}
		seen[t.Name] = 1
		for _, c := range t.Columns {
			if c.Type != "ref" || c.Table == "" || c.Table == t.Name {
				continue
			}
			if byName[c.Table] == nil {
				continue
			}
			if seen[c.Table] == 1 {
				deferFK[t.Name] = append(deferFK[t.Name], c.Name)
				continue
			}
			visit(byName[c.Table])
		}
		seen[t.Name] = 2
		out = append(out, t)
	}
	for _, t := range ts {
		visit(t)
	}
	return out, deferFK
}

func refFKConstraintSQL(t *Table, c *Column, n Names) string {
	od := c.OnDelete
	if od == "" {
		od = "restrict"
	}
	T := q(n.Schema) + "." + q(t.Name)
	return fmt.Sprintf(
		"alter table %s add constraint %s foreign key (%s) references %s.%s(id) on delete %s",
		T, q(trunc63(t.Name+"_"+c.Name+"_fkey")), q(c.Name), q(n.Schema), q(c.Table), od)
}

func addDeferredForeignKeys(p *Plan, created string, deferFK map[string][]string, _ []*Table, m *Manifest, n Names) {
	if len(deferFK) == 0 {
		return
	}
	for tbl, cols := range deferFK {
		for _, col := range cols {
			t := m.Table(tbl)
			if t == nil {
				continue
			}
			c := t.Column(col)
			if c == nil || c.Type != "ref" || created != c.Table {
				continue
			}
			p.add(Step{Op: "add_foreign_key", Target: tbl + "." + col, SQL: []string{refFKConstraintSQL(t, c, n)}})
		}
	}
}

func columnDef(t *Table, c *Column, n Names, skipFK ...[]string) string {
	var noFK []string
	if len(skipFK) > 0 {
		noFK = skipFK[0]
	}
	pt, _ := PGType(c.Type)
	d := q(c.Name) + " " + pt
	if c.Required {
		d += " not null"
	}
	if c.Default != nil {
		if ds, err := DefaultSQL(c); err == nil {
			d += " default " + ds
		}
	}
	if c.Type == "ref" && !strSliceHas(noFK, c.Name) {
		od := c.OnDelete
		if od == "" {
			od = "restrict"
		}
		d += fmt.Sprintf(" constraint %s references %s.%s(id) on delete %s", q(trunc63(t.Name+"_"+c.Name+"_fkey")), q(n.Schema), q(c.Table), od)
	}
	return d
}

func strSliceHas(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func checkExpr(c *Column) string {
	parts := []string{}
	col := q(c.Name)
	if c.Type == "enum" && len(c.Values) > 0 {
		vals := []string{}
		for _, v := range c.Values {
			vals = append(vals, QuoteLiteral(v))
		}
		parts = append(parts, fmt.Sprintf("%s in (%s)", col, strings.Join(vals, ", ")))
	}
	if c.MaxLength > 0 {
		parts = append(parts, fmt.Sprintf("char_length(%s) <= %d", col, c.MaxLength))
	}
	if c.Min != nil {
		parts = append(parts, fmt.Sprintf("%s >= %v", col, *c.Min))
	}
	if c.Max != nil {
		parts = append(parts, fmt.Sprintf("%s <= %v", col, *c.Max))
	}
	return strings.Join(parts, " and ")
}

func checkName(t, c string) string  { return q(trunc63(t + "_" + c + "_chk")) }
func uniqueName(t, c string) string { return q(trunc63(t + "_" + c + "_key")) }

func uniqueIndexSQL(T, table, col string) string {
	return fmt.Sprintf("create unique index if not exists %s on %s (%s) where deleted_at is null", uniqueName(table, col), T, q(col))
}

func dropUniqueSQL(schema, T, table, col string) []string {
	name := uniqueName(table, col)
	return []string{
		fmt.Sprintf("alter table %s drop constraint if exists %s", T, name),
		fmt.Sprintf("drop index if exists %s.%s", q(schema), name),
	}
}
func indexName(t string, cols []string) string {
	return q(trunc63(t + "_" + strings.Join(cols, "_") + "_idx"))
}

func createTableSQL(t *Table, n Names, skipFK []string) []string {
	T := q(n.Schema) + "." + q(t.Name)
	defs := []string{"id uuid primary key default gen_random_uuid()"}
	for _, c := range t.Columns {
		defs = append(defs, columnDef(t, c, n, skipFK))
	}
	defs = append(defs,
		"created_at timestamptz not null default now()",
		"created_by uuid default flutics_rt.current_user_id()",
		"updated_at timestamptz not null default now()",
		"updated_by uuid",
		"deleted_at timestamptz",
		"deleted_by uuid")
	out := []string{fmt.Sprintf("create table %s (\n  %s\n)", T, strings.Join(defs, ",\n  "))}
	for _, c := range t.Columns {
		if ce := checkExpr(c); ce != "" {
			out = append(out, fmt.Sprintf("alter table %s add constraint %s check (%s)", T, checkName(t.Name, c.Name), ce))
		}
		if c.Unique {
			out = append(out, uniqueIndexSQL(T, t.Name, c.Name))
		}
	}
	for _, idx := range t.Indexes {
		out = append(out, indexSQL(T, t.Name, idx))
	}
	out = append(out,
		fmt.Sprintf("create trigger flutics_touch before update on %s for each row execute function flutics_rt.touch_updated_at()", T),
		fmt.Sprintf("alter table %s enable row level security", T))
	return out
}

func indexSQL(T, table string, cols []string) string {
	qc := []string{}
	for _, c := range cols {
		qc = append(qc, q(c))
	}
	return fmt.Sprintf("create index if not exists %s on %s (%s)", indexName(table, cols), T, strings.Join(qc, ", "))
}

func queueTableHooks(fresh bool, pending *[]*Table, t *Table, p *Plan, n Names) {
	if len(t.Hooks) == 0 {
		return
	}
	if fresh {
		*pending = append(*pending, t)
		return
	}
	addTableHooks(p, t, n)
}

func addTableHooks(p *Plan, t *Table, n Names, op ...string) {
	if len(t.Hooks) == 0 {
		return
	}
	sqls := []string{}
	for _, stmt := range t.Hooks {
		sqls = append(sqls, strings.ReplaceAll(stmt, "{schema}", n.Schema))
	}
	stepOp := "migrate_data"
	if len(op) > 0 && op[0] != "" {
		stepOp = op[0]
	}
	p.add(Step{Op: stepOp, Target: t.Name + " hooks", SQL: sqls})
}

func diffTable(p *Plan, ot, t *Table, n Names) {
	diffTableAddColumns(p, ot, t, n)
	diffTableAlterColumns(p, ot, t, n)
	diffTableDropRemoved(p, ot, t, n)
	if ot != nil {
		addTableHooks(p, t, n)
	}
}

// tableAfterMigrateRenames returns a copy of ot with column names updated for migrate rename-column SQL.
func tableAfterMigrateRenames(ot *Table, migrate []string) *Table {
	if ot == nil {
		return nil
	}
	renames := map[string]string{}
	for _, stmt := range migrate {
		if m := renameColumnRE.FindStringSubmatch(stmt); len(m) == 3 {
			renames[m[1]] = m[2]
		}
	}
	if len(renames) == 0 {
		return ot
	}
	nt := &Table{
		Name: ot.Name, Visibility: ot.Visibility, ShareWith: ot.ShareWith,
		Indexes: ot.Indexes, RLS: ot.RLS, Columns: make([]*Column, 0, len(ot.Columns)),
	}
	for _, c := range ot.Columns {
		cp := *c
		if to, ok := renames[c.Name]; ok {
			cp.Name = to
		}
		nt.Columns = append(nt.Columns, &cp)
	}
	return nt
}

func diffTableAddColumns(p *Plan, ot, t *Table, n Names) {
	T := q(n.Schema) + "." + q(t.Name)
	for _, c := range t.Columns {
		oc := ot.Column(c.Name)
		if oc == nil {
			st := Step{Op: "add_column", Target: t.Name + "." + c.Name, SQL: []string{fmt.Sprintf("alter table %s add column %s", T, columnDef(t, c, n))}}
			if c.Required && c.Default == nil {
				st.Destructive = true
				st.Note = "required column without default fails if the table has rows"
			}
			if ce := checkExpr(c); ce != "" {
				st.SQL = append(st.SQL, fmt.Sprintf("alter table %s add constraint %s check (%s)", T, checkName(t.Name, c.Name), ce))
			}
			if c.Unique {
				st.SQL = append(st.SQL, uniqueIndexSQL(T, t.Name, c.Name))
			}
			p.add(st)
		}
	}
}

// sameDefault compares what the database gets: a stored manifest comes back from
// JSON with other Go types (3 is a float64) than one parsed from YAML.
func sameDefault(a, b *Column) bool {
	if a.Default == nil || b.Default == nil {
		return a.Default == nil && b.Default == nil
	}
	x, xerr := DefaultSQL(a)
	y, yerr := DefaultSQL(b)
	return xerr == nil && yerr == nil && x == y
}

func diffTableAlterColumns(p *Plan, ot, t *Table, n Names) {
	T := q(n.Schema) + "." + q(t.Name)
	for _, c := range t.Columns {
		oc := ot.Column(c.Name)
		if oc == nil {
			continue
		}
		target := t.Name + "." + c.Name
		C := q(c.Name)
		npt, _ := PGType(c.Type)
		opt, _ := PGType(oc.Type)
		if npt != opt || (c.Type == "ref") != (oc.Type == "ref") || c.Table != oc.Table || c.OnDelete != oc.OnDelete {
			sqls := []string{}
			if oc.Type == "ref" {
				sqls = append(sqls, fmt.Sprintf("alter table %s drop constraint if exists %s", T, q(trunc63(t.Name+"_"+c.Name+"_fkey"))))
			}
			sqls = append(sqls, fmt.Sprintf("alter table %s alter column %s type %s using %s::%s", T, C, npt, C, npt))
			if c.Type == "ref" {
				od := c.OnDelete
				if od == "" {
					od = "restrict"
				}
				sqls = append(sqls, fmt.Sprintf("alter table %s add constraint %s foreign key (%s) references %s.%s(id) on delete %s", T, q(trunc63(t.Name+"_"+c.Name+"_fkey")), C, q(n.Schema), q(c.Table), od))
			}
			destructive := !(opt == "integer" && (npt == "bigint" || npt == "numeric")) && !(npt == "text" && opt != "text")
			if oc.Type == "ref" || c.Type == "ref" {
				destructive = true
			}
			p.add(Step{Op: "alter_column_type", Target: target, Destructive: destructive, Note: opt + " -> " + npt, SQL: sqls})
		}
		if c.Required != oc.Required {
			if c.Required {
				p.add(Step{Op: "set_not_null", Target: target, Destructive: true, Note: "fails if existing rows are null",
					SQL: []string{fmt.Sprintf("alter table %s alter column %s set not null", T, C)}})
			} else {
				p.add(Step{Op: "drop_not_null", Target: target, SQL: []string{fmt.Sprintf("alter table %s alter column %s drop not null", T, C)}})
			}
		}
		if !sameDefault(c, oc) {
			s := fmt.Sprintf("alter table %s alter column %s drop default", T, C)
			if c.Default != nil {
				ds, _ := DefaultSQL(c)
				s = fmt.Sprintf("alter table %s alter column %s set default %s", T, C, ds)
			}
			p.add(Step{Op: "set_default", Target: target, SQL: []string{s}})
		}
		if nce, oce := checkExpr(c), checkExpr(oc); nce != oce {
			sqls := []string{fmt.Sprintf("alter table %s drop constraint if exists %s", T, checkName(t.Name, c.Name))}
			if ot.Name != t.Name {
				sqls = append(sqls, fmt.Sprintf("alter table %s drop constraint if exists %s", T, checkName(ot.Name, c.Name)))
			}
			if nce != "" {
				sqls = append(sqls, fmt.Sprintf("alter table %s add constraint %s check (%s)", T, checkName(t.Name, c.Name), nce))
			}
			p.add(Step{Op: "alter_check", Target: target, Destructive: narrows(oc, c), Note: "constraint changed", SQL: sqls})
		}
		if c.Unique != oc.Unique {
			var sqls []string
			if c.Unique {
				sqls = append(dropUniqueSQL(n.Schema, T, t.Name, c.Name), uniqueIndexSQL(T, t.Name, c.Name))
			} else {
				sqls = dropUniqueSQL(n.Schema, T, t.Name, c.Name)
			}
			p.add(Step{Op: "alter_unique", Target: target, SQL: sqls})
		}
	}
}

func diffTableDropRemoved(p *Plan, ot, t *Table, n Names) {
	T := q(n.Schema) + "." + q(t.Name)
	for _, oc := range ot.Columns {
		if t.Column(oc.Name) == nil {
			p.add(Step{Op: "drop_column", Target: t.Name + "." + oc.Name, Destructive: true, Note: "column data is deleted",
				SQL: []string{fmt.Sprintf("alter table %s drop column if exists %s cascade", T, q(oc.Name))}})
		}
	}
	oldIdx := map[string]bool{}
	for _, i := range ot.Indexes {
		oldIdx[strings.Join(i, ",")] = true
	}
	newIdx := map[string]bool{}
	for _, i := range t.Indexes {
		newIdx[strings.Join(i, ",")] = true
		if !oldIdx[strings.Join(i, ",")] {
			p.add(Step{Op: "create_index", Target: t.Name + "(" + strings.Join(i, ", ") + ")", SQL: []string{indexSQL(T, t.Name, i)}})
		}
	}
	for _, i := range ot.Indexes {
		if !newIdx[strings.Join(i, ",")] {
			p.add(Step{Op: "drop_index", Target: t.Name + "(" + strings.Join(i, ", ") + ")",
				SQL: []string{fmt.Sprintf("drop index if exists %s.%s", q(n.Schema), indexName(t.Name, i))}})
		}
	}
}

// narrows reports whether a constraint change can reject existing data.
func narrows(old, c *Column) bool {
	if c.Type == "enum" {
		for _, v := range old.Values {
			if !contains(c.Values, v) {
				return true
			}
		}
	}
	if c.MaxLength > 0 && (old.MaxLength == 0 || c.MaxLength < old.MaxLength) {
		return true
	}
	if c.Min != nil && (old.Min == nil || *c.Min > *old.Min) {
		return true
	}
	if c.Max != nil && (old.Max == nil || *c.Max < *old.Max) {
		return true
	}
	return false
}
