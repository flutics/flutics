package metering

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/org"
)

func systemCtx(ctx context.Context) context.Context {
	return org.WithSystem(ctx)
}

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

// Flush writes closed minute windows at most once (on conflict do nothing).
func (r *Runner) Flush(ctx context.Context, now time.Time) error {
	if !r.CellMode {
		return nil
	}
	win := r.minuteWindow(now)
	r.mu.Lock()
	if r.window.IsZero() {
		r.window = win
	}
	flushWin := r.window
	snap := make(map[org.ID]map[Meter]float64, len(r.buckets))
	for oid, meters := range r.buckets {
		snap[oid] = map[Meter]float64{}
		for m, v := range meters {
			snap[oid][m] = v
		}
	}
	if win.After(flushWin) {
		r.window = win
	}
	r.mu.Unlock()
	winEnd := flushWin.Add(time.Minute)
	for oid, meters := range snap {
		for m, v := range meters {
			if v <= 0 {
				continue
			}
			tag, err := r.DB.Exec(ctx, `insert into meadow.meter_events (org_id, meter, value, window_start, window_end)
				values ($1,$2,$3,$4,$5)
				on conflict (org_id, meter, window_start) do nothing`,
				oid.String(), string(m), v, flushWin, winEnd)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			r.mu.Lock()
			if r.buckets[oid] != nil {
				r.buckets[oid][m] -= v
				if r.buckets[oid][m] <= 0 {
					delete(r.buckets[oid], m)
				}
			}
			r.mu.Unlock()
		}
	}
	return nil
}

func (r *Runner) sampleDBStorage(ctx context.Context, now time.Time) error {
	if !r.CellMode {
		return nil
	}
	win := now.UTC().Truncate(time.Hour)
	rows, err := r.DB.Query(ctx, `
		select w.org_id, coalesce(sum(pg_total_relation_size(format('%I.%I', n.nspname, c.relname)::regclass)), 0)::float8
		from pg_class c
		join pg_namespace n on n.oid = c.relnamespace
		join meadow.apps a on n.nspname = a.schema_name
		join meadow.workspaces w on w.id = a.workspace_id
		where c.relkind = 'r'
		group by w.org_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var oid uuid.UUID
		var bytes float64
		if err := rows.Scan(&oid, &bytes); err != nil {
			return err
		}
		if bytes <= 0 {
			continue
		}
		gb := bytes / (1 << 30)
		winEnd := win.Add(time.Hour)
		_, err := r.DB.Exec(ctx, `insert into meadow.meter_events (org_id, meter, value, window_start, window_end)
			values ($1,$2,$3,$4,$5)
			on conflict (org_id, meter, window_start) do nothing`,
			oid.String(), string(DBStorageGBHours), gb, win, winEnd)
		if err != nil {
			return err
		}
	}
	return rows.Err()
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
				_ = r.Flush(systemCtx(ctx), now)
			}
		}
	}()
	go func() {
		h := time.NewTicker(time.Hour)
		defer h.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-h.C:
				_ = r.sampleDBStorage(systemCtx(ctx), now)
			}
		}
	}()
}
