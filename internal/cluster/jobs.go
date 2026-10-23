package cluster

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/meadow-platform/meadow/internal/metrics"
)

// Job is a cluster-wide periodic task.
type Job struct {
	Name   string
	Every  time.Duration
	Jitter time.Duration // random extra delay added to every next run
	// Delay is the wait before the first run: when the job row is created, and
	// before this instance claims the job after start-up.
	Delay time.Duration
	Run   func(ctx context.Context) error
}

// Scheduler claims due jobs. A claim atomically moves next_run_at forward
// (UPDATE … WHERE next_run_at <= now()), so whichever instance wins runs the
// job and the others see it as not due. No instance needs to be "the leader".
type Scheduler struct {
	Node *Node
	Jobs []Job
	Tick time.Duration // how often to look for due jobs (15s)
	wg   sync.WaitGroup
}

func (j Job) next() time.Duration {
	d := j.Every
	if j.Jitter > 0 {
		d += time.Duration(rand.Int64N(int64(j.Jitter)))
	}
	return d
}

// Claim returns true when this instance won the run of job (exported for tests).
func (s *Scheduler) Claim(ctx context.Context, j Job) (bool, error) {
	db := s.Node.DB
	if _, err := db.Exec(ctx, `insert into meadow.jobs(name, next_run_at) values ($1, now() + make_interval(secs => $2)) on conflict (name) do nothing`,
		j.Name, j.Delay.Seconds()); err != nil {
		return false, err
	}
	tag, err := db.Exec(ctx, `update meadow.jobs set next_run_at = now() + make_interval(secs => $2), last_run_at = now(), last_run_by = $3
		where name = $1 and next_run_at <= now()`, j.Name, j.next().Seconds(), s.Node.ID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Scheduler) runOnce(ctx context.Context, j Job) {
	ok, err := s.Claim(ctx, j)
	if err != nil {
		if ctx.Err() == nil {
			s.Node.Log.Warn("job claim failed", "job", j.Name, "err", err)
		}
		return
	}
	if !ok {
		return
	}
	err = func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %v", r)
			}
		}()
		return j.Run(ctx)
	}()
	metrics.ObserveJob(j.Name, err)
	msg := ""
	if err != nil {
		msg = err.Error()
		s.Node.Log.Debug("job failed", "job", j.Name, "err", err)
	}
	s.Node.DB.Exec(context.WithoutCancel(ctx), `update meadow.jobs set last_error = nullif($2, '') where name = $1`, j.Name, msg)
}

// Start runs the scheduler until ctx ends; Wait blocks until running jobs return.
func (s *Scheduler) Start(ctx context.Context) {
	tick := s.Tick
	if tick <= 0 {
		tick = 15 * time.Second
	}
	started := time.Now()
	for _, j := range s.Jobs {
		s.wg.Add(1)
		go func(j Job) {
			defer s.wg.Done()
			wait := j.Delay
			for {
				// Spread instances so they don't all poll in the same instant.
				wait += time.Duration(rand.Int64N(int64(tick)/4 + 1))
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
				if time.Since(started) >= j.Delay {
					s.runOnce(ctx, j)
				}
				wait = tick
			}
		}(j)
	}
}

// Wait blocks until all job loops have stopped (after ctx is cancelled).
func (s *Scheduler) Wait() { s.wg.Wait() }
