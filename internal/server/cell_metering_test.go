package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestCellMeteringAfterOrgResolution(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_meter")
	ctx := org.WithContext(context.Background(), org.DefaultID)
	acme, _ := org.ParseID("00000000-0000-0000-0000-000000000020")
	_, err := pool.Exec(ctx, `insert into meadow.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict do nothing`, acme.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	svc := core.New(pool, st, cfg)
	s := New(svc)
	h := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Host = "acme.cells.test"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("healthz: %d", rr.Code)
	}
	win := time.Now().UTC().Truncate(time.Minute)
	if err := svc.Meter.Flush(org.WithSystem(context.Background()), win); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from meadow.meter_events where org_id = $1 and meter in ('vcpu_seconds','egress_gb') and window_start = $2`,
		acme.String(), win).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("expected meter rows, got %d", n)
	}
}
