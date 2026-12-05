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
		{"cache:\n  - { name: rates, ttl: 1m, scope: team }", ok, "cache.rates.scope"},
		{"cache:\n  - { name: \"a:b\", ttl: 1m }", ok, "lowercase identifier"},
		{"cache:\n  - { name: a, ttl: 1m }\n  - { name: a, ttl: 1m }", ok, "duplicate"},
		{"realtime:\n  - { name: order, key: true }", ok, "authorize"},
		{"realtime:\n  - { name: order, authorize: \"select 1 from orders where ref = :key\" }", ok, "not declared"},
		{"realtime:\n  - { name: order, authorize: \"select 1 from orders for update\" }", ok, "realtime.order.authorize"},
		{"realtime:\n  - { name: order, require: \"Bad Group\" }", ok, "realtime.order.require"},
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
			} else if len(r.Compiled.Publishes["create_order"]) != 1 || r.Compiled.Channels["order"] == nil {
				t.Errorf("not compiled: %+v", r.Compiled)
			}
			continue
		}
		if r.OK() || !strings.Contains(r.Error(), c.want) {
			t.Errorf("%q %q: ok=%v %s, want %q", c.extra, c.sql, r.OK(), r.Error(), c.want)
		}
	}
	if _, err := Parse([]byte("manifest: 1\nname: x\nslug: shop\ncache:\n  - { name: a, ttl: 1m, nope: 1 }\n")); err == nil {
		t.Error("unknown cache key accepted")
	}
}
