package core

import (
	"context"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

func (s *Service) exportImporterSlugs(ctx context.Context, q querier, exporterID, exportName string) ([]string, error) {
	rows, err := q.Query(ctx, `select distinct a.slug from flutics.app_imports i
		join flutics.apps a on a.id = i.importer_app_id
		where i.exporter_app_id = $1 and i.export_name = $2
		order by a.slug`, exporterID, exportName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, err
		}
		out = append(out, slug)
	}
	return out, rows.Err()
}

func (s *Service) guardExportPlan(ctx context.Context, exporterID string, plan *manifest.Plan) error {
	for _, st := range plan.Steps {
		switch st.Op {
		case "drop_export_view":
			slugs, err := s.exportImporterSlugs(ctx, s.DB, exporterID, st.Target)
			if err != nil {
				return err
			}
			if len(slugs) > 0 {
				return errf(422, "cannot drop export %q: imported by app(s): %s", st.Target, strings.Join(slugs, ", "))
			}
		case "replace_export_view":
			if !st.Destructive {
				continue
			}
			slugs, err := s.exportImporterSlugs(ctx, s.DB, exporterID, st.Target)
			if err != nil {
				return err
			}
			if len(slugs) > 0 {
				return errf(422, "export %q contract changed; imported by app(s): %s — publish a new export name (e.g. %s) instead",
					st.Target, strings.Join(slugs, ", "), manifest.NextVersionName(st.Target))
			}
		}
	}
	return nil
}

// exportDependent is a view (or materialized view) built on one of an app's export views.
type exportDependent struct {
	export, schema, name, app string
	oid                       uint32
}

func exportDependents(ctx context.Context, q querier, exportSchema string) ([]exportDependent, error) {
	rows, err := q.Query(ctx, `select distinct v.relname, n.nspname, c.relname, coalesce(a.slug, ''), c.oid
		from pg_depend d
		join pg_rewrite r on r.oid = d.objid
		join pg_class c on c.oid = r.ev_class
		join pg_namespace n on n.oid = c.relnamespace
		join pg_class v on v.oid = d.refobjid
		join pg_namespace vn on vn.oid = v.relnamespace
		left join flutics.apps a on n.nspname in (a.schema_name, 'exports_' || a.schema_name)
		where d.classid = 'pg_rewrite'::regclass and d.refclassid = 'pg_class'::regclass
		  and vn.nspname = $1 and c.oid <> v.oid`, exportSchema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []exportDependent{}
	for rows.Next() {
		var d exportDependent
		if err := rows.Scan(&d.export, &d.schema, &d.name, &d.app, &d.oid); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// checkDependentsSurvive fails the publish if a CASCADE (in a hook, migration
// or column drop) removed another app's view.
func checkDependentsSurvive(ctx context.Context, tx pgx.Tx, n manifest.Names, deps []exportDependent) error {
	for _, d := range deps {
		if d.schema == n.Schema || d.schema == n.ExportSchema {
			continue
		}
		var alive bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from pg_class where oid = $1)`, d.oid).Scan(&alive); err != nil {
			return err
		}
		if !alive {
			return errf(422, "publish would drop view %q of app %q, which depends on export %q (check CASCADE in hooks and migrations)", d.name, d.app, d.export)
		}
	}
	return nil
}
