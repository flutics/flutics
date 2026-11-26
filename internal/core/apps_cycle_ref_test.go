package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestPublishCyclicRefFKPostgres(t *testing.T) {
	f := setup(t)
	slug := "cyref-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yml := fmt.Sprintf(`
manifest: 1
name: CyRef
slug: %s
toolchain: "2026.10"
tables:
  purchase_drafts:
    columns:
      title: { type: text }
    rls:
      select: "true"
      insert: "true"
  purchase_draft_lines:
    columns:
      draft_id: { type: ref, table: purchase_drafts, on_delete: cascade, required: true }
      alert_id: { type: ref, table: stock_alerts }
    rls:
      select: "true"
      insert: "true"
  stock_alerts:
    columns:
      item_id: { type: ref, table: items, on_delete: cascade, required: true }
      draft_line_id: { type: ref, table: purchase_draft_lines }
    rls:
      select: "true"
      insert: "true"
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err := f.publish(t, f.wsA, f.owner, yml)
	must(t, err)
}
