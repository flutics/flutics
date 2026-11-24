package metering

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/org"
)

type Meter string

const (
	VCPUSeconds      Meter = "vcpu_seconds"
	EgressGB         Meter = "egress_gb"
	DBStorageGBHours Meter = "db_storage_gb_hours"
)

type Runner struct {
	DB       *pgxpool.Pool
	CellMode bool
	mu       sync.Mutex
	buckets  map[org.ID]map[Meter]float64
	window   time.Time
}

func New(db *pgxpool.Pool, cell bool) *Runner {
	return &Runner{DB: db, CellMode: cell, buckets: map[org.ID]map[Meter]float64{}}
}

func (r *Runner) minuteWindow(now time.Time) time.Time {
	return now.UTC().Truncate(time.Minute)
}

func (r *Runner) Add(orgID org.ID, m Meter, v float64) {
	if !r.CellMode || v <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buckets[orgID] == nil {
		r.buckets[orgID] = map[Meter]float64{}
	}
	r.buckets[orgID][m] += v
}

func (r *Runner) ObserveRequest(orgID org.ID, d time.Duration) {
	r.Add(orgID, VCPUSeconds, d.Seconds())
}

func (r *Runner) ObserveEgress(orgID org.ID, bytes int) {
	if bytes <= 0 {
		return
	}
	r.Add(orgID, EgressGB, float64(bytes)/(1<<30))
}

// Flush writes the current open minute window (idempotent per contract).
func (r *Runner) Flush(ctx context.Context, now time.Time) error {
	if !r.CellMode {
		return nil
	}
	win := r.minuteWindow(now)
	winEnd := win.Add(time.Minute)
	r.mu.Lock()
	snap := r.buckets
	r.buckets = map[org.ID]map[Meter]float64{}
	r.window = win
	r.mu.Unlock()
	for oid, meters := range snap {
		for m, v := range meters {
			if v <= 0 {
				continue
			}
			_, err := r.DB.Exec(ctx, `insert into meadow.meter_events (org_id, meter, value, window_start, window_end)
				values ($1,$2,$3,$4,$5)
				on conflict (org_id, meter, window_start) do update set value = meter_events.value + excluded.value`,
				oid.String(), string(m), v, win, winEnd)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) Start(ctx context.Context) {
	if !r.CellMode {
		return
	}
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				_ = r.Flush(ctx, now)
			}
		}
	}()
}
