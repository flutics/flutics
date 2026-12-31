package core

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
)

var userCheckRe = regexp.MustCompile(`(?i)\b(current_user_id|current_user_email|current_user_kind|has_group)\s*\(`)

func mentions(sql, name string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(sql)
}

// warnOpenImport warns when queries let every user of m read a shared export.
// share_with admits an app, not a person, so the check on the person has to be
// in the query, the export or the row-level rules of the exporter's tables.
// shortcut: matches names in the SQL text, fine for a warning, parse it if this ever refuses.
func warnOpenImport(vr *manifest.Result, importer *manifest.Manifest, exporter *manifest.Manifest, app string, e *manifest.Export) {
	if e.Kind != "view" || e.Visibility == manifest.Public || userCheckRe.MatchString(e.SQL) {
		return
	}
	checked := false
	for _, t := range exporter.Tables {
		if t.Name != e.Name && !mentions(e.SQL, t.Name) {
			continue
		}
		if checked = userCheckRe.MatchString(t.RLS.Select); !checked {
			break // one open table is enough to leak
		}
	}
	if checked {
		return
	}
	var open []string
	for id, q := range vr.Compiled.Queries {
		if q.Query.Require == "" && q.Query.Connection == "" && mentions(q.SQL, e.Name) && !userCheckRe.MatchString(q.SQL) {
			open = append(open, id)
		}
	}
	if len(open) > 0 {
		slices.Sort(open)
		vr.Warnings = append(vr.Warnings, manifest.Issue{Path: "imports." + app + "." + e.Name,
			Message: "every user of this app can read this shared export through " + strings.Join(open, ", ") + "; add require: <group> to the query, or check the user in its SQL"})
	}
	warnOpenImportMetrics(vr, importer, app, e)
}

// warnOpenImportMetrics warns when semantic metrics over e lack requires:.
func warnOpenImportMetrics(vr *manifest.Result, importer *manifest.Manifest, app string, e *manifest.Export) {
	s := importer.Semantic
	if s == nil {
		return
	}
	if open := s.OpenMetricsOnExport(e.Name); len(open) > 0 {
		vr.Warnings = append(vr.Warnings, manifest.Issue{Path: "imports." + app + "." + e.Name,
			Message: "every user of this app can read this shared export through metric " + strings.Join(open, ", ") + "; add requires: [<group>] to the metric"})
	}
}

// ValidateManifest is manifest.Validate plus the warnings that need the
// workspace's other apps. Publish reports imports that cannot be resolved.
func (s *Service) ValidateManifest(ctx context.Context, wsID string, m *manifest.Manifest) *manifest.Result {
	vr := manifest.Validate(m)
	if !vr.OK() {
		return vr
	}
	for _, ref := range m.ParsedImports() {
		ex, err := s.appBySlugInWorkspace(ctx, WorkspaceID(wsID), AppSlug(ref.App))
		if err != nil {
			continue
		}
		em, err := s.liveManifest(ctx, ex.VersionID)
		if err != nil {
			continue
		}
		if e := em.Export(ref.Export); e != nil && e.Visibility != manifest.Private {
			warnOpenImport(vr, m, em, ref.App, e)
		}
	}
	return vr
}
