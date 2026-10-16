package core

import (
	"strings"
	"testing"
	"time"
)

func TestQueryMaxRowsTruncated(t *testing.T) {
	f := setup(t)
	f.s.Cfg.DefaultMaxRows = 2
	f.s.Cfg.MaxRows = 2
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Lim
slug: lim-rows
version: 1.0.0
queries:
  - id: nums
    sql: select n from generate_series(1, 5) as n
`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.RunQuery(ctx, pr.App.ID, "nums", nil, f.ident(t, f.alice, f.wsA))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.RowCount != 2 || res.Reason != "rows" {
		t.Fatalf("truncated=%v reason=%q rows=%d", res.Truncated, res.Reason, res.RowCount)
	}
}

func TestQueryMaxBytesTruncated(t *testing.T) {
	f := setup(t)
	f.s.Cfg.MaxResultBytes = 80
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Lim
slug: lim-bytes
version: 1.0.0
queries:
  - id: wide
    sql: select repeat('x', 40) as payload from generate_series(1, 10) as n
    limits:
      max_bytes: 80
`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.RunQuery(ctx, pr.App.ID, "wide", nil, f.ident(t, f.alice, f.wsA))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.Reason != "bytes" || res.RowCount < 1 {
		t.Fatalf("truncated=%v reason=%q rows=%d", res.Truncated, res.Reason, res.RowCount)
	}
}

func TestQueryRowLargerThanByteCap(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Lim
slug: lim-huge-row
version: 1.0.0
queries:
  - id: wide
    sql: select repeat('x', 200) as payload
    limits:
      max_bytes: 50
`)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.RunQuery(ctx, pr.App.ID, "wide", nil, f.ident(t, f.alice, f.wsA))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || res.Reason != "bytes" || res.RowCount != 0 {
		t.Fatalf("truncated=%v reason=%q rows=%d", res.Truncated, res.Reason, res.RowCount)
	}
}

func TestQueryTimeoutErrorNamesLimit(t *testing.T) {
	f := setup(t)
	f.s.Cfg.MaxQueryTimeout = 30 * time.Second
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Lim
slug: lim-timeout
version: 1.0.0
queries:
  - id: slow
    sql: select sum(a.i * b.j) from generate_series(1, 4000000) a(i) cross join generate_series(1, 30) b(j)
    limits:
      timeout: 200ms
`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.RunQuery(ctx, pr.App.ID, "slow", nil, f.ident(t, f.alice, f.wsA))
	if status(err) != 408 {
		t.Fatalf("status %d err=%v", status(err), err)
	}
	if !strings.Contains(err.Error(), "200ms") {
		t.Fatalf("message %q", err.Error())
	}
}
