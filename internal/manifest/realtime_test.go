package manifest

import (
	"strings"
	"testing"
)

const liveManifest = `
manifest: 1
name: Shop
slug: shop
tables:
  orders:
    columns: { ref: { type: text } }
    rls: { select: "true", insert: "true" }
EXTRA
actions:
  - id: create_order
    kind: insert_data
    table: orders
    args: { ref: {} }
    publishes:
      - { channel: order, sql: "SQL" }
`

const liveSections = `cache:
  - { name: rates, ttl: 10m }
realtime:
  - { name: order, key: true, authorize: "select 1 from orders where ref = :key" }`

func TestValidateCacheAndRealtime(t *testing.T) {
	const ok = "select :ref::text as key, '{}'::jsonb as data"
	for _, c := range []struct{ extra, sql, want string }{
		{liveSections, ok, ""},
		{liveSections, "delete from orders", "only SELECT"},
		{liveSections, "select :nope as key", "not declared"},
		{"", ok, "not declared in realtime"},
		{"cache:\n  - { name: rates }", ok, "cache.rates.ttl"},
		{"cache:\n  - { name: rates, ttl: 25h }", ok, "cache.rates.ttl"},
		{"cache:\n  - { name: \"a:b\", ttl: 1m }", ok, "lowercase identifier"},
		{"cache:\n  - { name: a, ttl: 1m }\n  - { name: a, ttl: 1m }", ok, "duplicate"},
		{"realtime:\n  - { name: order, key: true }", ok, "authorize"},
		{"realtime:\n  - { name: order, authorize: \"select 1 from orders where ref = :key\" }", ok, "not declared"},
		{"realtime:\n  - { name: order, authorize: \"select 1 from orders for update\" }", ok, "realtime.order.authorize"},
		{"realtime:\n  - { name: order, authorize: \"select 1 into zz from orders\" }", ok, "SELECT INTO"},
		{"realtime:\n  - { name: order, require: Not A Slug }", ok, "realtime.order.require"},
		{"kind: dataset\n" + liveSections, ok, "datasets"},
	} {
		m, err := Parse([]byte(strings.NewReplacer("EXTRA", c.extra, "SQL", c.sql).Replace(liveManifest)))
		if err != nil {
			t.Fatal(err)
		}
		r := Validate(m)
		if c.want == "" {
			if !r.OK() {
				t.Errorf("valid manifest: %s", r.Error())
			}
			continue
		}
		if r.OK() || !strings.Contains(r.Error(), c.want) {
			t.Errorf("%q %q: ok=%v %s, want %q", c.extra, c.sql, r.OK(), r.Error(), c.want)
		}
	}
	for _, bad := range []string{"cache:\n  - { name: a, ttl: 1m, nope: 1 }", "cache: [null]", "realtime: [null]", "actions:\n  - { id: a, kind: insert_data, publishes: [null] }", "actions:\n  - { id: a, kind: insert_data, caches: [null] }", "actions:\n  - { id: a, kind: insert_data, caches: [{ nope: 1 }] }"} {
		if _, err := Parse([]byte("manifest: 1\nname: x\nslug: shop\n" + bad + "\n")); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	for kind, want := range map[string]string{
		"kind: transaction\n    mutations: [{ kind: insert, table: orders, set: { ref: x } }]": "not declared in realtime",
		"kind: call_webhook\n    request: { url: \"https://example.com\" }":                    "no transaction to publish from",
	} {
		src := strings.NewReplacer("EXTRA", "", "SQL", "select 1", "kind: insert_data\n    table: orders", kind).Replace(liveManifest)
		m, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if r := Validate(m); !strings.Contains(r.Error(), want) {
			t.Errorf("%q: %s, want %q", kind, r.Error(), want)
		}
	}
}

func TestValidateCacheWrites(t *testing.T) {
	const ok = "select :ref::text as key, 1 as value"
	for _, c := range []struct{ kind, ns, sql, want string }{
		{"", "rates", ok, ""},
		{"", "nope", ok, "not declared in cache"},
		{"", "rates", "delete from orders", "only SELECT"},
		{"", "rates", "select :nope as key, 1 as value", "not declared"},
		{"call_webhook\n    request: { url: \"https://example.com\" }", "rates", ok, "no transaction to cache from"},
		{"transaction\n    mutations: [{ kind: insert, table: orders, set: { ref: x } }]", "nope", "select 'a' as key, 1 as value", "not declared in cache"},
	} {
		src := strings.NewReplacer("EXTRA", liveSections, "publishes:", "caches:", `{ channel: order, sql: "SQL" }`, "{ namespace: "+c.ns+", sql: \""+c.sql+"\" }").Replace(liveManifest)
		if c.kind != "" {
			src = strings.Replace(src, "insert_data\n    table: orders", c.kind, 1)
		}
		m, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if r := Validate(m); c.want == "" && !r.OK() || c.want != "" && !strings.Contains(r.Error(), c.want) {
			t.Errorf("%q %q %q: %s, want %q", c.kind, c.ns, c.sql, r.Error(), c.want)
		}
	}
}

func TestValidateQueue(t *testing.T) {
	for typ, want := range map[string]string{"text": "", "file": "cannot take file arguments"} {
		m, err := Parse([]byte("manifest: 1\nname: x\nslug: shop\ntables:\n  t:\n    columns: { f: { type: " + typ + " } }\n    rls: { insert: \"true\" }\nactions:\n  - { id: a, kind: insert_data, table: t, args: { f: { type: " + typ + " } }, queue: true }\n"))
		if err != nil {
			t.Fatal(err)
		}
		r := Validate(m)
		if !m.Actions[0].Queue || want == "" && !r.OK() || want != "" && !strings.Contains(r.Error(), want) {
			t.Errorf("%s: %s, want %q", typ, r.Error(), want)
		}
	}
}
