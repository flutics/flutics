package core

import (
	"strings"
	"testing"
)

const agentPagingApp = `
manifest: 1
name: Items
slug: items
toolchain: "2026.10"
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls: { select: "true", insert: "true" }
actions:
  - id: add_item
    kind: insert_data
    table: items
    args: { title: {} }
queries:
  - id: paged
    sql: "select id, title from items order by title"
    limits: { max_bytes: 150 }
  - id: unordered
    sql: "select id, title from items"
    limits: { max_rows: 2 }
  - id: commented
    sql: "select id, title from items order by title -- newest first"
`

// seedItems publishes the paging fixture and inserts n rows, returning the app
// and the titles in insertion order.
func seedItems(t *testing.T, n int) (*fixture, string, []string) {
	t.Helper()
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, agentPagingApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	titles := make([]string, n)
	for i := range titles {
		titles[i] = "item-" + strings.Repeat("x", 20) + string(rune('a'+i))
		if _, err := f.s.RunAction(ctx, res.App.ID, "add_item", map[string]any{"title": titles[i]}, alice, nil); err != nil {
			t.Fatal(err)
		}
	}
	return f, res.App.ID, titles
}

func TestAgentPageSQLKeepsTrailingLineComment(t *testing.T) {
	wrapped, args := agentPageSQL("select id from items -- explanation", 0, 10, 20)
	want := "select * from (\nselect id from items -- explanation\n) q limit ($1::text)::bigint offset ($2::text)::bigint"
	if wrapped != want {
		t.Fatalf("wrapped sql:\n%q\nwant:\n%q", wrapped, want)
	}
	if len(args) != 2 || args[0] != 11 || args[1] != 20 {
		t.Fatalf("args = %v", args)
	}
	if got, _ := agentPageSQL("select 1;", 1, 5, 0); got != "select * from (\nselect 1\n) q limit ($2::text)::bigint offset ($3::text)::bigint" {
		t.Fatalf("semicolon trimming: %q", got)
	}
}

func TestAgentPagingHandlesTrailingLineComment(t *testing.T) {
	f, appID, _ := seedItems(t, 2)
	alice := f.ident(t, f.alice, f.wsA)
	res, err := f.s.RunQueryPage(ctx, appID, "commented", nil, alice, &AgentQueryOptions{PageSize: 1})
	if err != nil {
		t.Fatalf("query ending in a line comment failed to page: %v", err)
	}
	if !res.Paged || res.NextCursor == "" {
		t.Fatalf("expected a first page with a cursor: %+v", res)
	}
	offset, err := f.s.AgentCursorOffset(res.NextCursor, appID, "commented", nil)
	must(t, err)
	next, err := f.s.RunQueryPage(ctx, appID, "commented", nil, alice, &AgentQueryOptions{PageSize: 1, Offset: offset})
	must(t, err)
	if next.RowCount == 0 {
		t.Fatalf("page 2 empty: %+v", next)
	}
}

func TestAgentPagingContinuesAfterByteTrim(t *testing.T) {
	f, appID, titles := seedItems(t, 5)
	alice := f.ident(t, f.alice, f.wsA)
	seen := map[string]bool{}
	offset := 0
	pages := 0
	for page := 0; page < 10; page++ {
		res, err := f.s.RunQueryPage(ctx, appID, "paged", nil, alice, &AgentQueryOptions{PageSize: 100, Offset: offset})
		must(t, err)
		pages++
		if res.RowCount == 0 {
			t.Fatalf("page %d returned no rows", page)
		}
		for _, row := range res.Rows {
			title := row["title"].(string)
			if seen[title] {
				t.Fatalf("row %q returned twice", title)
			}
			seen[title] = true
		}
		if res.NextCursor == "" {
			break
		}
		// A byte-truncated page yields a continuation cursor at exactly the
		// rows returned, so the walk reaches every row without skipping any.
		if !res.Truncated || res.Reason != "bytes" {
			t.Fatalf("page %d should be byte-truncated: %+v", page, res)
		}
		next, err := f.s.AgentCursorOffset(res.NextCursor, appID, "paged", nil)
		must(t, err)
		if next != offset+res.RowCount {
			t.Fatalf("cursor offset %d, want %d", next, offset+res.RowCount)
		}
		offset = next
	}
	if pages < 2 {
		t.Fatalf("expected the byte budget to split the result, got %d page(s)", pages)
	}
	if len(seen) != len(titles) {
		t.Fatalf("walked %d of %d rows: %v", len(seen), len(titles), seen)
	}
	for _, title := range titles {
		if !seen[title] {
			t.Fatalf("row %q was skipped", title)
		}
	}
}

func TestAgentPagingRequiresOrderBy(t *testing.T) {
	f, appID, _ := seedItems(t, 3)
	alice := f.ident(t, f.alice, f.wsA)
	res, err := f.s.RunQueryPage(ctx, appID, "unordered", nil, alice, &AgentQueryOptions{PageSize: 1})
	must(t, err)
	if res.Paged || res.NextCursor != "" || res.HasMore {
		t.Fatalf("unordered query must not hand out a cursor: %+v", res)
	}
	if !res.Truncated || res.Reason != "rows" || res.RowCount != 2 {
		t.Fatalf("unordered query should be one truncated page: %+v", res)
	}
}

func TestAgentBudgetKeySeparatesTokens(t *testing.T) {
	u := "user-1"
	if AgentBudgetKey(u, "t-a") == AgentBudgetKey(u, "t-b") {
		t.Fatal("different token ids must not share a limiter key")
	}
	if AgentBudgetKey(u, "") == AgentBudgetKey(u, "") {
		// session-style (no token id) uses user key
	}
	if AgentBudgetKey(u, "") != "agent:user:"+u {
		t.Fatalf("empty token id: %q", AgentBudgetKey(u, ""))
	}
}
