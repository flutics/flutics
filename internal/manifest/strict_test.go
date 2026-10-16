package manifest

import (
	"strings"
	"testing"
)

func TestRejectsUnknownKeys(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{base + "fooz: 1\n", "fooz: unknown key"},
		{
			`manifest: 1
name: Test
slug: test-app
tables:
  items:
    colums:
      x: text
`,
			"tables.items.colums: unknown key",
		},
		{`manifest: 1
name: Test
slug: test-app
tables:
  items:
    columns:
      title: { type: text, requred: true }
    rls:
      select: "true"
`, "tables.items.columns.title.requred: unknown key"},
		{base + "queries:\n  - id: q\n    rate_limit: 10/min\n    sql: \"select 1\"\n    limts: { max_rows: 10 }\n", "queries.q.limts: unknown key"},
		{base + "queries:\n  - id: q\n    rate_limit: 10/min\n    sql: \"select 1\"\n    args:\n      n: { typ: int }\n", "queries.q.args.n.typ: unknown key"},
		{base + "actions:\n  - id: create_x\n    kind: insert_data\n    table: items\n    argz: {}\n", "actions.create_x.argz: unknown key"},
		{base + "actions:\n  - id: create_x\n    kind: insert_data\n    table: items\n    limits: { max_rows: 10 }\n", "actions.create_x.limits.max_rows: unknown key"},
		{base + "exports:\n  - name: e\n    kind: view\n    sql: \"select 1\"\n    colums: {}\n", "exports.e.colums: unknown key"},
		{base + "connections:\n  - name: sf\n    kid: snowflake\n", "connections[0].kid: unknown key"},
	}
	for _, tc := range cases {
		_, err := Parse([]byte(tc.src))
		if err == nil {
			t.Fatalf("expected error for %q", tc.want)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("want error containing %q, got %q", tc.want, err.Error())
		}
	}
}

func TestRejectsCacheKey(t *testing.T) {
	src := base + "queries:\n  - id: q\n    rate_limit: 10/min\n    sql: \"select 1\"\n    cache: 5m\n"
	_, err := Parse([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "cache: unknown key") {
		t.Fatalf("cache must be rejected, got %v", err)
	}
}
