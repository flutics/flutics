package manifest

import (
	"strings"
	"testing"
)

func TestPlanFreshPublishDefersHooks(t *testing.T) {
	m := mustParse(t, `
manifest: 1
name: HookDefer
slug: hook-defer
toolchain: "2026.10"
tables:
  early:
    columns:
      key: { type: text, required: true }
    hooks:
      - "create or replace view {schema}.v_early as select id from {schema}.later"
    rls:
      select: "true"
      insert: "true"
  later:
    columns:
      label: { type: text }
    rls:
      select: "true"
      insert: "true"
`)
	n := Names{Schema: "app_hd", ExportSchema: "exports_app_hd", Role: "app_hd_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	p := BuildPlan(nil, m, n)
	var createLater, hooksEarly int
	for i, s := range p.Steps {
		if s.Op == "create_table" && s.Target == "later" {
			createLater = i
		}
		if s.Op == "post_import_hooks" && strings.HasPrefix(s.Target, "early hooks") {
			hooksEarly = i
		}
	}
	if createLater == 0 || hooksEarly == 0 {
		t.Fatalf("expected create_table later and early hooks steps, summary: %v", p.Summary())
	}
	if hooksEarly <= createLater {
		t.Fatalf("early hooks at %d must run after create later at %d", hooksEarly, createLater)
	}
}
