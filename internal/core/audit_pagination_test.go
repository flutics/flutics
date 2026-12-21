package core

import (
	"bytes"
	"context"
	"encoding/csv"
	"testing"
)

func TestListAuditPaginationNoDroppedRows(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	const action = "test.audit.page.rows"
	const total = 23
	const page = 5

	_, err := f.s.DB.Exec(ctx, `insert into flutics.audit_events(actor_kind, actor_id, workspace_id, action, ts)
		select 'user', $1, $2, $3, now() - (n || ' seconds')::interval from generate_series(1, $4) n`,
		f.alice.ID, f.wsA.ID, action, total)
	must(t, err)

	seen := map[int64]bool{}
	var cursor int64
	for {
		items, next, err := f.s.ListAudit(ctx, AuditFilter{
			WorkspaceID: f.wsA.ID,
			Action:      action,
			Limit:       page,
			Cursor:      cursor,
		})
		must(t, err)
		for _, e := range items {
			if seen[e.ID] {
				t.Fatalf("duplicate id %d", e.ID)
			}
			seen[e.ID] = true
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	if len(seen) != total {
		t.Fatalf("got %d ids, want %d", len(seen), total)
	}
}

func TestExportAuditCSVFilteredBatching(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	const action = "test.audit.export.batch"
	const match = 550
	const other = 12

	_, err := f.s.DB.Exec(ctx, `insert into flutics.audit_events(actor_kind, actor_id, workspace_id, action, ts)
		select 'user', $1, $2, $3, now() - (n || ' seconds')::interval from generate_series(1, $4) n`,
		f.alice.ID, f.wsA.ID, action, match)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.audit_events(actor_kind, actor_id, workspace_id, action, ts)
		select 'user', $1, $2, 'test.audit.export.other', now() - (n || ' seconds')::interval from generate_series(1, $3) n`,
		f.alice.ID, f.wsA.ID, other)
	must(t, err)

	var buf bytes.Buffer
	must(t, f.s.ExportAudit(ctx, AuditFilter{WorkspaceID: f.wsA.ID, Action: action}, "csv", &buf, nil))

	r := csv.NewReader(bytes.NewReader(buf.Bytes()))
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	must(t, err)
	if len(rows) != match+1 {
		t.Fatalf("csv rows = %d, want %d (+ header)", len(rows), match+1)
	}
	if rows[0][3] != "action" {
		t.Fatalf("header: %v", rows[0])
	}
	for i, row := range rows[1:] {
		if row[3] != action {
			t.Fatalf("row %d action %q", i+1, row[3])
		}
	}
}
