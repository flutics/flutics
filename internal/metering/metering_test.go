package metering

import (
	"context"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestFlushIdempotent(t *testing.T) {
	pool, _, _ := testdb.Open(t, "meter_flush")
	r := New(pool, true)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	r.Add(org.DefaultID, VCPUSeconds, 2)
	now := time.Now().UTC().Truncate(time.Minute)
	if err := r.Flush(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(ctx, now); err != nil {
		t.Fatal(err)
	}
	var v float64
	if err := pool.QueryRow(ctx, `select value from meadow.meter_events where meter = 'vcpu_seconds' and window_start = $1`, now).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatalf("value %v", v)
	}
}

func TestCellOffNoWrite(t *testing.T) {
	pool, _, _ := testdb.Open(t, "meter_off")
	r := New(pool, false)
	r.Add(org.DefaultID, VCPUSeconds, 9)
	_ = r.Flush(context.Background(), time.Now())
	var n int
	pool.QueryRow(context.Background(), `select count(*) from meadow.meter_events`).Scan(&n)
	if n != 0 {
		t.Fatalf("expected 0 rows, got %d", n)
	}
}
