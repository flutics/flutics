package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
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
					st.Target, strings.Join(slugs, ", "), nextExportVersion(st.Target))
			}
		}
	}
	return nil
}

func nextExportVersion(name string) string {
	i := strings.LastIndex(name, "_v")
	if i < 0 {
		return name + "_v2"
	}
	var v int
	fmt.Sscanf(name[i+2:], "%d", &v)
	return fmt.Sprintf("%s_v%d", name[:i], v+1)
}
