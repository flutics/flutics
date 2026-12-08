package manifest

import (
	"strings"
	"testing"
	"time"
)

func TestCronNext(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ expr, after, want string }{
		{"*/15 * * * *", "2026-12-08 10:07", "2026-12-08 10:15"},
		{"0 9 * * 1-5", "2026-12-11 09:00", "2026-12-14 09:00"}, // Friday 09:00 -> Monday
		{"30 2 1 * *", "2026-12-08 00:00", "2027-01-01 02:30"},
		{"0 0 29 2 *", "2026-12-08 00:00", "2028-02-29 00:00"},
		{"0 8 * * 7", "2026-12-08 00:00", "2026-12-13 08:00"},   // 7 is Sunday
		{"0 12 15 * 1", "2026-12-08 00:00", "2026-12-14 12:00"}, // day-of-month or day-of-week
	} {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		if got := cr.Next(at(c.after)); !got.Equal(at(c.want)) {
			t.Errorf("%s after %s = %s, want %s", c.expr, c.after, got, c.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* * 0 * *", "*/0 * * * *", "5-1 * * * *", "a * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestScheduleValidation(t *testing.T) {
	base := `
manifest: 1
name: S
slug: s-app
tables:
  t: { columns: { note: { type: text, required: true } }, rls: { select: "true", insert: "true" } }
actions:
  - { id: ping, kind: insert_data, table: t, args: { note: {} } }
schedules:
`
	for name, c := range map[string]struct{ yaml, want string }{
		"ok":          {"  - { name: a, every: 1m, action: ping, args: { note: x } }", ""},
		"both":        {"  - { name: a, every: 1m, cron: '* * * * *', action: ping, args: { note: x } }", "exactly one"},
		"neither":     {"  - { name: a, action: ping, args: { note: x } }", "exactly one"},
		"too fast":    {"  - { name: a, every: 30s, action: ping, args: { note: x } }", "at least"},
		"bad cron":    {"  - { name: a, cron: '99 * * * *', action: ping, args: { note: x } }", "bad value"},
		"never":       {"  - { name: a, cron: '0 0 30 2 *', action: ping, args: { note: x } }", "never matches"},
		"bad name":    {"  - { name: A-b, every: 1m, action: ping, args: { note: x } }", "must match"},
		"no action":   {"  - { name: a, every: 1m, action: nope }", "must be an action"},
		"missing arg": {"  - { name: a, every: 1m, action: ping }", "required argument"},
		"extra arg":   {"  - { name: a, every: 1m, action: ping, args: { note: x, z: 1 } }", "not an argument"},
		"duplicate":   {"  - { name: a, every: 1m, action: ping, args: { note: x } }\n  - { name: a, every: 2m, action: ping, args: { note: x } }", "duplicate"},
		"unknown key": {"  - { name: a, every: 1m, action: ping, args: { note: x }, nope: 1 }", "nope"},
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
