package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const deletedRetentionDays = 30

// PurgeDeletedRows hard-deletes rows whose archive window has passed, in every
// app schema, as the system connection. A row is removed only when it is past
// retention and no live or still-retained row references it via a foreign key.
// Dependent tables are purged before parents. Runs under the retention cluster lock.
// In cell mode it is a no-op unless FLUTICS_CELL_DELETED_PURGE is enabled.
func (s *Service) PurgeDeletedRows(ctx context.Context) error {
	if s.Cfg.Cell.Mode && !s.Cfg.Cell.DeletedPurge {
		slog.InfoContext(ctx, "deleted rows are not purged: the purge is off in cell mode",
			"enable_with", "FLUTICS_CELL_DELETED_PURGE=true", "preview_with", "flutics-server -purge-count")
		return nil
	}
	return db.WithLock(ctx, s.DB, db.LockDeletedPurge, func(*pgxpool.Conn) error {
		return s.eachOrg(ctx, func(ctx context.Context) error {
			orgID, hasOrg := org.FromContext(ctx)
			rows, err := s.DB.Query(ctx, `select schema_name from flutics.apps order by 1`)
			if err != nil {
				if hasOrg {
					return fmt.Errorf("org %s: list apps: %w", orgID, err)
				}
				return err
			}
			schemas, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				if hasOrg {
					return fmt.Errorf("org %s: list apps: %w", orgID, err)
				}
				return err
			}
			var purgeErr error
			for _, schema := range schemas {
				rel, err := s.purgeSchema(ctx, schema)
				if err != nil {
					if hasOrg {
						slog.ErrorContext(ctx, "purge schema failed", "org_id", orgID, "schema", schema, "err", err)
						purgeErr = errors.Join(purgeErr, fmt.Errorf("org %s: %s: %w", orgID, schema, err))
					} else {
						purgeErr = errors.Join(purgeErr, fmt.Errorf("%s: %w", schema, err))
					}
					continue
				}
				if rel > 0 {
					args := []any{"schema", schema, "deleted", rel, "retention_days", deletedRetentionDays}
					if hasOrg {
						args = append([]any{"org_id", orgID}, args...)
					}
					slog.InfoContext(ctx, "deleted rows purged", args...)
				}
			}
			return purgeErr
		})
	})
}

type inboundFK struct {
	constraint string
	childTable string
	childCols  []string
	parentCols []string
	noArchive  bool // the child table has no deleted_at, so its rows are always live
}

// purgeSchema purges one app schema in a single transaction. The locks come
// first: a row or foreign key added while it runs could otherwise make a delete
// cascade onto a live row. Read committed lets each delete see what was
// committed while the purge waited for a lock.
func (s *Service) purgeSchema(ctx context.Context, schema string) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	n := names("", "", schema)
	at, err := newServerTx(ctx, tx, n.Owner, manifest.QuoteIdent(schema)+", flutics_rt",
		[2]string{"lock_timeout", "5s"}, [2]string{"statement_timeout", "5min"})
	if err != nil {
		return 0, err
	}
	if err := containApp(ctx, at, n); err != nil {
		return 0, err
	}
	tables, err := appTables(ctx, at, schema)
	if err != nil {
		return 0, err
	}
	expired := map[string]int64{}
	err = at.asRole(n.Owner, func() error {
		for _, t := range tables { // adding a foreign key needs a stronger lock on the table it references
			if _, err := at.Exec(ctx, "lock table "+purgeTable(schema, t)+" in row exclusive mode"); err != nil {
				return fmt.Errorf("lock table %s: %w", t, err)
			}
		}
		for _, t := range tables { // a row that references a locked row cannot be inserted
			tag, err := at.Exec(ctx, fmt.Sprintf("select 1 from %s as t where %s for update", purgeTable(schema, t), purgeWhere(t, nil)), deletedRetentionDays)
			if err != nil {
				return fmt.Errorf("lock rows of %s: %w", t, err)
			}
			expired[t] = tag.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	inbound, err := appInboundFKs(ctx, at, schema)
	if err != nil {
		return 0, err
	}
	at.server = false
	var rel int64
	var purgeErr error
	for _, t := range tables {
		if expired[t] == 0 {
			continue
		}
		if err := at.clean(ctx); err != nil { // a trigger of the previous table may have changed the time limits
			return 0, err
		}
		sp, err := at.Begin(ctx)
		if err != nil {
			return 0, err
		}
		sql := purgeDeleteSQL(schema, t, inbound)
		tag, err := sp.Exec(ctx, sql, deletedRetentionDays)
		if err != nil {
			_ = sp.Rollback(ctx)
			purgeErr = errors.Join(purgeErr, fmt.Errorf("table %s: %w", t, err))
			slog.ErrorContext(ctx, "purge table failed", "schema", schema, "table", t, "err", err)
			continue
		}
		if err := sp.Commit(ctx); err != nil {
			return rel, err
		}
		rel += tag.RowsAffected()
	}
	if err := at.Commit(ctx); err != nil {
		return 0, err
	}
	return rel, purgeErr
}

func purgeDeleteSQL(schema, table string, inbound map[string][]inboundFK) string {
	return fmt.Sprintf("%sdelete from %s as t where %s", purgeBlockedCTE(schema, table, inbound), purgeTable(schema, table), purgeWhere(table, inbound))
}

func purgeTable(schema, table string) string {
	return manifest.QuoteIdent(schema) + "." + manifest.QuoteIdent(table)
}

const purgeRetentionWindow = "now() - make_interval(days => ($1::text)::int)"

// purgeWhere is true for archived rows past retention that may be hard-deleted.
// With inbound it needs purgeBlockedCTE in front of the statement; inbound nil
// skips the reference checks (used to count all rows past retention).
func purgeWhere(table string, inbound map[string][]inboundFK) string {
	where := "t.deleted_at < " + purgeRetentionWindow
	if len(inbound[table]) > 0 {
		where += " and not exists (select 1 from blocked b where b.tab = t.tableoid and b.rid = t.ctid)"
	}
	return where
}

// purgeBlockedCTE lists the expired rows that must stay: those a live or retained
// row references, and, step by step, those a blocked row references. Deleting one
// would cascade onto the live row. `union` drops repeats, so FK cycles end.
func purgeBlockedCTE(schema, table string, inbound map[string][]inboundFK) string {
	if len(inbound[table]) == 0 {
		return ""
	}
	var seeds, steps []string
	seen := map[string]bool{table: true}
	for queue := []string{table}; len(queue) > 0; queue = queue[1:] {
		for _, ref := range inbound[queue[0]] {
			P, C := purgeTable(schema, queue[0]), purgeTable(schema, ref.childTable)
			join := make([]string, len(ref.parentCols))
			for i := range ref.parentCols {
				join[i] = fmt.Sprintf("c.%s = p.%s", manifest.QuoteIdent(ref.childCols[i]), manifest.QuoteIdent(ref.parentCols[i]))
			}
			on := strings.Join(join, " and ")
			stays := "(c.deleted_at is null or c.deleted_at >= " + purgeRetentionWindow + ")"
			if ref.noArchive {
				stays = "true"
			}
			seeds = append(seeds, fmt.Sprintf("select p.tableoid, p.ctid from %s p where p.deleted_at < %s and exists (select 1 from %s c where %s and %s)",
				P, purgeRetentionWindow, C, on, stays))
			if ref.noArchive {
				continue
			}
			steps = append(steps, fmt.Sprintf("select p.tableoid, p.ctid from %s c join %s p on %s where c.tableoid = b.tab and c.ctid = b.rid and p.deleted_at < %s",
				C, P, on, purgeRetentionWindow))
			if !seen[ref.childTable] {
				seen[ref.childTable] = true
				queue = append(queue, ref.childTable)
			}
		}
	}
	if len(steps) == 0 {
		return fmt.Sprintf("with blocked(tab, rid) as (%s) ", strings.Join(seeds, " union all "))
	}
	return fmt.Sprintf("with recursive blocked(tab, rid) as (select * from (%s) seed union select n.* from blocked b cross join lateral (%s) n) ",
		strings.Join(seeds, " union all "), strings.Join(steps, " union all "))
}

// PurgeCount is what the purge would do to one workspace's archived rows past retention.
type PurgeCount struct {
	Org, Workspace string
	Delete, Kept   int64
	Oldest         *time.Time
}

// CountDeletedRows reports what the purge would remove, per workspace of every
// active org, without changing anything. In cell mode, when FLUTICS_CELL_DELETED_PURGE
// is off, the scheduled purge deletes nothing; -purge-count still previews every org.
func (s *Service) CountDeletedRows(ctx context.Context) ([]PurgeCount, error) {
	var out []PurgeCount
	err := s.eachOrg(ctx, func(ctx context.Context) error {
		rows, err := s.DB.Query(ctx, `select o.slug, w.slug, array(select a.schema_name from flutics.apps a where a.workspace_id = w.id order by 1)
			from flutics.workspaces w
			join flutics.orgs o on o.id = w.org_id
			order by o.slug, w.slug`)
		if err != nil {
			return err
		}
		type workspace struct {
			Org, Slug string
			Schemas   []string
		}
		workspaces, err := pgx.CollectRows(rows, pgx.RowToStructByPos[workspace])
		if err != nil {
			return err
		}
		var errs error
		for _, w := range workspaces {
			c := PurgeCount{Org: w.Org, Workspace: w.Slug}
			for _, schema := range w.Schemas {
				errs = errors.Join(errs, s.countPurgeSchema(ctx, schema, &c))
			}
			out = append(out, c)
		}
		return errs
	})
	return out, err
}

func (s *Service) countPurgeSchema(ctx context.Context, schema string, c *PurgeCount) error {
	tables, err := appTables(ctx, s.DB, schema)
	if err != nil {
		return fmt.Errorf("%s: %w", schema, err)
	}
	inbound, err := appInboundFKs(ctx, s.DB, schema)
	if err != nil {
		return fmt.Errorf("%s: %w", schema, err)
	}
	var errs error
	for _, t := range tables {
		del, kept, oldest, err := s.countPurgeTable(ctx, schema, t, inbound)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s.%s: %w", schema, t, err))
			continue
		}
		c.Delete += del
		c.Kept += kept
		if oldest != nil && (c.Oldest == nil || oldest.Before(*c.Oldest)) {
			c.Oldest = oldest
		}
	}
	return errs
}

// countPurgeTable reads as the table's owner, in a read-only transaction.
func (s *Service) countPurgeTable(ctx context.Context, schema, table string, inbound map[string][]inboundFK) (deleteN, keptN int64, oldest *time.Time, err error) {
	var owner string
	if err := s.DB.QueryRow(ctx, `select pg_get_userbyid(c.relowner) from pg_class c
		join pg_namespace n on n.oid = c.relnamespace
		where n.nspname = $1 and c.relname = $2`, schema, table).Scan(&owner); err != nil {
		return 0, 0, nil, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return 0, 0, nil, err
	}
	defer tx.Rollback(ctx)
	for _, stmt := range []string{
		`set local statement_timeout = '60s'`,
		`set local lock_timeout = '5s'`,
		`set local search_path = pg_catalog`,
		`set local row_security = off`, // fail rather than count with rows hidden
		`set local role ` + manifest.QuoteIdent(owner),
	} {
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return 0, 0, nil, err
		}
	}
	T := manifest.QuoteIdent(schema) + "." + manifest.QuoteIdent(table)
	// Two subqueries: inside an aggregate filter the reference checks would run once per row.
	err = tx.QueryRow(ctx, fmt.Sprintf(`%sselect d.n, e.n - d.n, e.oldest
		from (select count(*) as n from %s as t where %s) d,
		(select count(*) as n, min(t.deleted_at) as oldest from %s as t where %s) e`,
		purgeBlockedCTE(schema, table, inbound), T, purgeWhere(table, inbound), T, purgeWhere(table, nil)), strconv.Itoa(deletedRetentionDays)).Scan(&deleteN, &keptN, &oldest)
	return deleteN, keptN, oldest, err
}

func appInboundFKs(ctx context.Context, q querier, schema string) (map[string][]inboundFK, error) {
	rows, err := q.Query(ctx, `select con.oid::text, parent.relname, child.relname, parent_att.attname, child_att.attname, u.ord,
			not exists (select 1 from pg_attribute a where a.attrelid = child.oid and a.attname = 'deleted_at' and not a.attisdropped)
		from pg_constraint con
		join pg_class child on child.oid = con.conrelid
		join pg_class parent on parent.oid = con.confrelid
		join pg_namespace n on n.oid = child.relnamespace
		join unnest(con.conkey) with ordinality u(attnum, ord) on true
		join unnest(con.confkey) with ordinality v(attnum, ord) on v.ord = u.ord
		join pg_attribute child_att on child_att.attrelid = child.oid and child_att.attnum = u.attnum and not child_att.attisdropped
		join pg_attribute parent_att on parent_att.attrelid = parent.oid and parent_att.attnum = v.attnum and not parent_att.attisdropped
		where n.nspname = $1 and con.contype = 'f' and parent.relnamespace = n.oid
		order by parent.relname, child.relname, u.ord`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type partial struct {
		constraint string
		child      string
		childCol   []string
		parentCol  []string
		noArchive  bool
	}
	byKey := map[string]*partial{}
	var order []string
	for rows.Next() {
		var constraint, parent, child, parentCol, childCol string
		var ord int
		var noArchive bool
		if err := rows.Scan(&constraint, &parent, &child, &parentCol, &childCol, &ord, &noArchive); err != nil {
			return nil, err
		}
		key := parent + "\x00" + constraint
		p := byKey[key]
		if p == nil {
			p = &partial{constraint: constraint, child: child, noArchive: noArchive}
			byKey[key] = p
			order = append(order, key)
		}
		p.parentCol = append(p.parentCol, parentCol)
		p.childCol = append(p.childCol, childCol)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string][]inboundFK{}
	for _, key := range order {
		p := byKey[key]
		parent := strings.SplitN(key, "\x00", 2)[0]
		out[parent] = append(out[parent], inboundFK{
			constraint: p.constraint,
			childTable: p.child,
			childCols:  p.childCol,
			parentCols: p.parentCol,
			noArchive:  p.noArchive,
		})
	}
	return out, nil
}

// appTables lists archive tables in child-before-parent FK order.
func appTables(ctx context.Context, q querier, schema string) ([]string, error) {
	rows, err := q.Query(ctx, `select c.relname, coalesce(p.relname, '') from pg_class c
		join pg_namespace n on n.oid = c.relnamespace
		left join pg_constraint fk on fk.conrelid = c.oid and fk.contype = 'f'
		left join pg_class p on p.oid = fk.confrelid and p.relnamespace = n.oid
		where n.nspname = $1 and c.relkind = 'r'
		and exists (select 1 from pg_attribute a where a.attrelid = c.oid and a.attname = 'deleted_at' and not a.attisdropped)`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := map[string]bool{}
	parents := map[string][]string{}
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, err
		}
		tables[child] = true
		if parent != "" {
			parents[child] = append(parents[child], parent)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}
	sort.Strings(names)
	for child := range parents {
		sort.Strings(parents[child])
	}

	visited := map[string]bool{}
	ordered := make([]string, 0, len(names))
	var visit func(string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		for _, parent := range parents[name] {
			if tables[parent] {
				visit(parent)
			}
		}
		ordered = append(ordered, name)
	}
	for _, name := range names {
		visit(name)
	}
	for i, j := 0, len(ordered)-1; i < j; i, j = i+1, j-1 {
		ordered[i], ordered[j] = ordered[j], ordered[i]
	}
	return ordered, nil
}

func archiveUpgradeSteps(m *manifest.Manifest, n manifest.Names) []manifest.Step {
	p := manifest.BuildPlan(m, m, n)
	var out []manifest.Step
	for _, s := range p.Steps {
		switch s.Op {
		case "no_force_rls", "platform_columns", "soft_delete", "policies":
			out = append(out, s)
		}
	}
	return out
}

// UpgradeArchiveDDL applies idempotent archive metadata DDL (columns, trigger,
// policies) for every published app so pre-release schemas work without republish.
// A per-app failure is logged; remaining apps are attempted and errors returned.
// Instances that start together take turns on the archive DDL lock: concurrent
// `create index if not exists` on the same table can still collide in the
// catalog, so the whole pass is serialized across the cluster.
func (s *Service) UpgradeArchiveDDL(ctx context.Context, log *slog.Logger) error {
	return db.WithLock(ctx, s.DB, db.LockArchiveDDL, func(*pgxpool.Conn) error {
		return s.upgradeArchiveDDL(ctx, log)
	})
}

func (s *Service) upgradeArchiveDDL(ctx context.Context, log *slog.Logger) error {
	rows, err := s.DB.Query(ctx, `select a.id, a.workspace_id, a.schema_name, v.manifest
		from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.current_version_id is not null
		order by a.slug`)
	if err != nil {
		return err
	}
	type app struct {
		id, wsID, schema string
		manifest         []byte
	}
	apps := []app{}
	for rows.Next() {
		var a app
		if err := rows.Scan(&a.id, &a.wsID, &a.schema, &a.manifest); err != nil {
			rows.Close()
			return err
		}
		apps = append(apps, a)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	var upgradeErr error
	for _, a := range apps {
		m, err := manifest.FromJSON(a.manifest)
		if err != nil {
			upgradeErr = errors.Join(upgradeErr, fmt.Errorf("app %s manifest: %w", a.id, err))
			if log != nil {
				log.Error("archive DDL upgrade", "app", a.id, "err", err)
			}
			continue
		}
		n := names(a.id, a.wsID, a.schema)
		steps := archiveUpgradeSteps(m, n)
		if len(steps) == 0 {
			continue
		}
		raw, err := s.DB.Begin(ctx)
		if err != nil {
			return err
		}
		err = func() error {
			defer raw.Rollback(ctx)
			tx, err := newServerTx(ctx, raw, n.Owner, publishPath(a.schema))
			if err != nil {
				return err
			}
			if err := containApp(ctx, tx, n); err != nil {
				return err
			}
			for _, st := range steps {
				if err := execPlanStep(ctx, tx, st, n); err != nil {
					return fmt.Errorf("%s %s: %w", st.Op, st.Target, err)
				}
			}
			if err := tx.Commit(ctx); err != nil {
				return fmt.Errorf("commit: %w", err)
			}
			return nil
		}()
		if err != nil {
			upgradeErr = errors.Join(upgradeErr, fmt.Errorf("%s: %w", m.Slug, err))
			if log != nil {
				log.Error("archive DDL upgrade", "app", m.Slug, "err", err)
			}
			continue
		}
		if log != nil {
			log.Info("archive DDL upgraded", "app", m.Slug, "schema", a.schema, "steps", len(steps))
		}
	}
	return upgradeErr
}
