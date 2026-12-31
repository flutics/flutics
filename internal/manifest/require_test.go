package manifest

import (
	"fmt"
	"strings"
	"testing"
)

func TestQueryRequireValidation(t *testing.T) {
	const app = `
manifest: 1
name: Gate
slug: gate
access: { link_check: gate }
tables:
  items:
    columns: { label: { type: text }, owner_id: { type: user }, n: { type: int } }
    rls: { select: "true", insert: "true" }
queries:
  - id: gate
    allow_anonymous: true
    sql: "select count(*)::int as n from items"
  - id: gated
    require: %s
    sql: "select label from items"
actions:
  - id: add
    kind: transaction
    mutations:
      - { kind: insert, table: items, args: { %s } }
`
	for _, c := range []struct{ app, want string }{
		{fmt.Sprintf(app, "hr", `label: "$user_email", owner_id: "$user_id"`), ""},
		{fmt.Sprintf(app, "3d-team", `label: "$user_id"`), ""},
		{fmt.Sprintf(app, "'HR Team'", `label: "x"`), "queries.gated.require"},
		{fmt.Sprintf(app, "hr", `owner_id: "$user_email"`), "$user_email only fits"},
		{fmt.Sprintf(app, "hr", `n: "$user_id"`), "$user_id only fits"},
		{strings.Replace(fmt.Sprintf(app, "hr", `label: "x"`), "allow_anonymous: true", "allow_anonymous: true\n    require: hr", 1), "access.link_check"},
	} {
		m, err := Parse([]byte(c.app))
		if err != nil {
			t.Fatal(err)
		}
		r := Validate(m)
		if got := r.Error(); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("want %q, got %q", c.want, got)
		}
	}
}
