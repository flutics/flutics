package core

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

func TestOpenImportWarning(t *testing.T) {
	const exporter = `
manifest: 1
name: Src
slug: src
tables:
  deals:
    columns: { title: { type: text }, owner_id: { type: user } }
    rls: { select: "RLS", insert: "true" }
  notes:
    columns: { body: { type: text } }
    rls: { select: "true" }
exports:
  - { name: deals_v1, visibility: VIS, share_with: ["app:reader"], sql: "SQL", columns: { id: { type: uuid }, title: { type: text } } }
`
	const importer = `
manifest: 1
name: Reader
slug: reader
imports: [src.deals_v1]
queries:
  - id: all_deals
    sql: "QUERY"
`
	plain := "select id, title from deals"
	for name, c := range map[string]struct {
		rls, vis, sql, query string
		warn                 bool
	}{
		"open":              {"true", "protected", plain, "select title from deals_v1", true},
		"checked in query":  {"true", "protected", plain, "select title from deals_v1 where has_group('sales')", false},
		"require on query":  {"true", "protected", plain, "select title from deals_v1\"\n    require: \"sales", false},
		"checked in export": {"true", "protected", plain + " where owner_id = current_user_id()", "select title from deals_v1", false},
		"checked in rls":    {"owner_id = current_user_id()", "protected", plain, "select title from deals_v1", false},
		"one open table":    {"owner_id = current_user_id()", "protected", "select n.id, n.body as title from notes n join deals d on true", "select title from deals_v1", true},
		"public export":     {"true", "public", plain, "select title from deals_v1", false},
		"import not read":   {"true", "protected", plain, "select 1 as deals_v10", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			src := strings.NewReplacer("RLS", c.rls, "VIS", c.vis, "SQL", c.sql).Replace(exporter)
			if c.vis == "public" {
				src = strings.Replace(src, `, share_with: ["app:reader"]`, "", 1)
			}
			_, err := f.publish(t, f.wsA, f.owner, src)
			must(t, err)
			y := strings.Replace(importer, "QUERY", c.query, 1)
			pr, err := f.publish(t, f.wsA, f.owner, y)
			must(t, err)
			n := 0
			for _, w := range pr.Validation.Warnings {
				if w.Path == "imports.src.deals_v1" {
					n++
					if !strings.Contains(w.Message, "all_deals") {
						t.Fatalf("warning does not name the query: %s", w.Message)
					}
				}
			}
			if (n == 1) != c.warn || n > 1 {
				t.Fatalf("warnings: %+v", pr.Validation.Warnings)
			}
		})
	}
}

func TestOpenImportMetricWarning(t *testing.T) {
	const exporter = `
manifest: 1
name: Src
slug: src
tables:
  deals:
    columns: { title: { type: text }, owner_id: { type: user } }
    rls: { select: "true", insert: "true" }
exports:
  - { name: deals_v1, visibility: VIS, share_with: ["app:reader"], sql: "SQL", columns: { id: { type: uuid }, title: { type: text } } }
`
	const importer = `
manifest: 1
name: Reader
slug: reader
imports: [src.deals_v1]
semantic:
  models:
    - name: deals
      table: deals_v1
      columns: { title: text }
      dimensions:
        - { name: title, type: categorical }
      measures:
        - { name: n, agg: count, column: title }
  metrics:
METRICS
`
	type tc struct {
		rls, vis, sql, metrics string
		warn                   bool
	}
	for name, c := range map[string]tc{
		"open metric":        {"true", "protected", "select id, title from deals", "    - { name: deal_count, type: simple, measure: n }", true},
		"requires on metric": {"true", "protected", "select id, title from deals", "    - { name: deal_count, type: simple, measure: n, requires: [sales] }", false},
		"checked in export":  {"true", "protected", "select id, title from deals where owner_id = current_user_id()", "    - { name: deal_count, type: simple, measure: n }", false},
		"leaf requires":      {"true", "protected", "select id, title from deals", "    - { name: deal_count, type: simple, measure: n, requires: [sales] }\n    - { name: twice, type: derived, expr: deal_count + deal_count }", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			src := strings.NewReplacer("RLS", c.rls, "VIS", c.vis, "SQL", c.sql).Replace(exporter)
			_, err := f.publish(t, f.wsA, f.owner, src)
			must(t, err)
			y := strings.Replace(importer, "METRICS", c.metrics, 1)
			pr, err := f.publish(t, f.wsA, f.owner, y)
			must(t, err)
			n := 0
			for _, w := range pr.Validation.Warnings {
				if w.Path == "imports.src.deals_v1" && strings.Contains(w.Message, "metric") {
					n++
					if !strings.Contains(w.Message, "deal_count") {
						t.Fatalf("warning does not name the metric: %s", w.Message)
					}
				}
			}
			if (n == 1) != c.warn || n > 1 {
				t.Fatalf("warnings: %+v", pr.Validation.Warnings)
			}
		})
	}
}

func TestOpenImportMetricWarningNamesOnlySharedMetrics(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, `
manifest: 1
name: Src
slug: src
tables:
  deals:
    columns: { title: { type: text } }
    rls: { select: "true", insert: "true" }
exports:
  - { name: deals_v1, visibility: protected, share_with: ["app:reader"], sql: "select id, title from deals", columns: { id: { type: uuid }, title: { type: text } } }
`)
	must(t, err)
	m, err := manifest.Parse([]byte(`
manifest: 1
name: Reader
slug: reader
imports: [src.deals_v1]
tables:
  notes:
    columns: { body: { type: text } }
    rls: { select: "true", insert: "true" }
semantic:
  models:
    - name: deals
      table: deals_v1
      columns: { title: text }
      dimensions: [{ name: title, type: categorical }]
      measures: [{ name: n, agg: count, column: title }]
    - name: notes
      table: notes
      dimensions: [{ name: body, type: categorical }]
      measures: [{ name: note_n, agg: count, column: body }]
  metrics:
    - { name: b_deals, type: simple, measure: n }
    - { name: a_deals, type: simple, measure: n }
    - { name: note_count, type: simple, measure: note_n }
`))
	must(t, err)
	vr := f.s.ValidateManifest(ctx, f.wsA.ID, m)
	if !vr.OK() {
		t.Fatalf("errors: %+v", vr.Errors)
	}
	var got []string
	for _, w := range vr.Warnings {
		if strings.Contains(w.Message, "through metric") {
			got = append(got, w.Message)
		}
	}
	if len(got) != 1 || !strings.Contains(got[0], "through metric a_deals, b_deals;") {
		t.Fatalf("metric warnings: %q", got)
	}
}
