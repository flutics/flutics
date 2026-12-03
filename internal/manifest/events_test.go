package manifest

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

const emitManifest = `
manifest: 1
name: Shop
slug: shop
tables:
  orders:
    columns: { ref: { type: text } }
    rls: { select: "true", insert: "true" }
actions:
  - id: create_order
    kind: insert_data
    table: orders
    args: { ref: {} }
    emits:
      - type: TYPE
        sql: "SQL"
`

func TestValidateEmits(t *testing.T) {
	for _, c := range []struct{ typ, sql, want string }{
		{"shop.order_created.v1", "select ref as subject, '{}'::jsonb as data from orders where ref = :ref", ""},
		{"billing.order_created.v1", "select 1 from orders", "own slug"},
		{"shop.order_created", "select 1 from orders", "own slug"},
		{"shop.order_created.v1", "delete from orders", "only SELECT"},
		{"shop.order_created.v1", "select 1 from flutics.users", "schema-qualified"},
		{"shop.order_created.v1", "select :nope from orders", "not declared"},
	} {
		m, err := Parse([]byte(strings.NewReplacer("TYPE", c.typ, "SQL", c.sql).Replace(emitManifest)))
		if err != nil {
			t.Fatal(err)
		}
		r := Validate(m)
		if c.want == "" && !r.OK() || c.want != "" && (r.OK() || !strings.Contains(r.Error(), c.want)) {
			t.Errorf("%s %s: ok=%v %s, want %q", c.typ, c.sql, r.OK(), r.Error(), c.want)
		}
	}
}

const subManifest = `
manifest: 1
name: Billing
slug: billing
tables:
  rows:
    columns: { ref: { type: text }, client_ref: { type: uuid } }
    rls: { select: "true", insert: "true" }
actions:
  - id: open_v1
    kind: insert_data
    table: rows
    args: { ref: {}, client_ref: { type: uuid } }
exports:
  - name: open_v1
    kind: action
    share_with: [app:sales]
subscribes:
  - on: sales.order_confirmed.v1
    action: open_v1
    for_each: lines
    only: produced
    args:
      ref: "{{data.number}}/{{item.line_id}}"
      client_ref: "{{uuid:event.id,item.line_id}}"
`

func TestSubscriptions(t *testing.T) {
	parse := func(y string) (*Manifest, *Result) {
		m, err := Parse([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		return m, Validate(m)
	}
	m, r := parse(subManifest)
	if !r.OK() {
		t.Fatal(r.Error())
	}
	ev := &EventEnvelope{ID: "e1", Data: map[string]any{"number": float64(10000001), "lines": []any{
		map[string]any{"line_id": "a", "produced": true},
		map[string]any{"line_id": "b", "produced": false},
		map[string]any{"line_id": "c", "produced": true},
	}}}
	calls, err := m.Subscribes[0].Calls(ev)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := m.Subscribes[0].Calls(ev)
	if len(calls) != 2 || calls[0].Key != "0" || calls[1].Key != "2" || calls[0].Args["ref"] != "10000001/a" {
		t.Fatalf("calls %+v", calls)
	}
	if calls[0].Args["client_ref"] != again[0].Args["client_ref"] || calls[0].Args["client_ref"] == calls[1].Args["client_ref"] {
		t.Fatalf("client_ref not stable per line: %+v %+v", calls, again)
	}
	ev.Data["lines"] = make([]any, MaxForEach+1)
	if _, err := m.Subscribes[0].Calls(ev); !errors.Is(err, ErrTooManyItems) {
		t.Fatalf("oversized fan-out: %v", err)
	}
	ev.Data["lines"] = []any{map[string]any{"line_id": "a", "produced": true}}
	delete(ev.Data, "number")
	if _, err := m.Subscribes[0].Calls(ev); err == nil {
		t.Fatal("expected an error for a missing interpolated value")
	}
	for from, to := range map[string]string{
		"on: sales.order_confirmed.v1": "on: billing.order_confirmed.v1",
		"action: open_v1":              "action: nope",
		"{{data.number}}":              "{{env.number}}",
		"    for_each: lines\n":        "",
		"      ref:":                   "      nope:",
	} {
		if _, r := parse(strings.Replace(subManifest, from, to, 1)); r.OK() {
			t.Errorf("replacing %q with %q should not validate", from, to)
		}
	}
}

func TestCoerceKeepsExactNumbers(t *testing.T) {
	limit := float64(9007199254740992)
	for _, c := range []struct{ typ, in, want string }{
		{"bigint", "9007199254740993", "9007199254740993"},
		{"number", "12345678901234567.89", "12345678901234567.89"},
		{"number", "5.0", "5"},
		{"int", "1e3", "1000"},
		{"bigint", "18014398509481990", "18014398509481990"},
		{"bigint", "1234567890123456800", "1234567890123456800"},
	} {
		got, err := (&Arg{Name: "n", Type: c.typ}).Coerce(json.Number(c.in))
		if err != nil || *got != c.want {
			t.Fatalf("%s %s: %v %v", c.typ, c.in, got, err)
		}
	}
	if _, err := (&Arg{Name: "n", Type: "bigint", Max: &limit}).Coerce(json.Number("9007199254740993")); err == nil {
		t.Fatal("a value above max passed")
	}
	for _, v := range []string{"0.1", "99.99", "1152921504606846976"} {
		l, _ := strconv.ParseFloat(v, 64)
		if _, err := (&Arg{Name: "n", Type: "number", Min: &l, Max: &l}).Coerce(json.Number(v)); err != nil {
			t.Fatalf("%s at its own limit: %v", v, err)
		}
	}
	for _, v := range []string{"9223372036854775808", "9007199254740993.5", "1" + strings.Repeat("0", maxNumberLen)} {
		if got, err := (&Arg{Name: "n", Type: "bigint"}).Coerce(json.Number(v)); err == nil {
			t.Fatalf("accepted %.30s as %s", v, *got)
		}
	}
}
