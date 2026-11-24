package core

import (
	"context"
	"sync"
	"time"
)

// Usage counts executed queries and actions in memory; Flush adds them to
// flutics.usage_hourly (additive, so every instance flushes its own counts).
type Usage struct {
	mu sync.Mutex
	n  map[string]int64
}

// Add increments a metric.
func (u *Usage) Add(metric string, n int64) {
	if u == nil {
		return
	}
	u.mu.Lock()
	if u.n == nil {
		u.n = map[string]int64{}
	}
	u.n[metric] += n
	u.mu.Unlock()
}

// Flush writes and resets the counters; on failure they are kept for the next try.
func (s *Service) FlushUsage(ctx context.Context) error {
	u := s.Usage
	u.mu.Lock()
	cur := u.n
	u.n = nil
	u.mu.Unlock()
	for metric, n := range cur {
		if _, err := s.DB.Exec(ctx, `insert into flutics.usage_hourly(hour, metric, n) values (date_trunc('hour', now()), $1, $2)
			on conflict (hour, metric) do update set n = flutics.usage_hourly.n + excluded.n`, metric, n); err != nil {
			u.Add(metric, n)
			return err
		}
		delete(cur, metric)
	}
	return nil
}

// RunUsageFlusher flushes every minute and once more when ctx ends.
func (s *Service) RunUsageFlusher(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			s.FlushUsage(fctx)
			cancel()
			return
		case <-t.C:
			s.FlushUsage(ctx)
		}
	}
}

// UsageLast24h sums a metric over the last 24 hours (hour buckets).
func (s *Service) UsageLast24h(ctx context.Context, metric string) (int64, error) {
	var n int64
	err := s.DB.QueryRow(ctx, `select coalesce(sum(n), 0) from flutics.usage_hourly where metric = $1 and hour > now() - interval '24 hours'`, metric).Scan(&n)
	return n, err
}
