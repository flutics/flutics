package manifest

import (
	"strings"
	"testing"
)

func TestLinksSearchValidation(t *testing.T) {
	base := `
manifest: 1
name: S
slug: s-app
tables:
  t: { columns: { name: { type: text } }, rls: { select: "true" } }
queries:
  - { id: find, sql: "select 'c' as type, id::text as id, name as title from t where name ilike :q", args: { q: { type: text, required: true } } }
  - { id: uuidq, sql: "select 1 as x where :q is null", args: { q: { type: uuid, required: true } } }
  - { id: noarg, sql: "select 1 as x" }
`
	for name, c := range map[string]struct{ yaml, want string }{
		"ok":            {"links: { contact: '/contacts/{id}' }\nsearch: { query: find }", ""},
		"no {id}":       {"links: { contact: /contacts }", "contain {id}"},
		"relative":      {"links: { contact: 'contacts/{id}' }", "start with /"},
		"protocol-rel":  {"links: { contact: '//evil.test/{id}' }", "start with /"},
		"bad type":      {"links: { Contact: '/c/{id}' }", "must match"},
		"unknown query": {"search: { query: nope }", "unknown query"},
		"no q arg":      {"search: { query: noarg }", "argument q"},
		"q not text":    {"search: { query: uuidq }", "argument q"},
		"unknown key":   {"search: { query: find, action: x }", "action"},
	} {
		m, err := Parse([]byte(base + c.yaml))
		got := ""
		if err != nil {
			got = err.Error()
		} else if r := Validate(m); !r.OK() {
			for _, e := range r.Errors {
				got += e.String() + "; "
			}
		}
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
