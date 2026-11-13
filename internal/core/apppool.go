package core

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// defaultPoolWait bounds how long an app runtime session waits for a slot
// before the request fails with 503. Long enough to absorb a burst, short
// enough that a saturated app answers instead of hanging.
const defaultPoolWait = 2 * time.Second

// appPool bounds concurrent app runtime sessions: per app, and globally so a
// reserved slice of the pool stays available to platform traffic. A zero
// limit disables that bound, so an instance with no knobs set behaves exactly
// like the plain pgx pool.
type appPool struct {
	mu     sync.Mutex
	perApp int
	global chan struct{} // nil: nothing reserved, app traffic may use the whole pool
	wait   time.Duration
	apps   map[string]*appSem
}

type appSem struct {
	ch  chan struct{}
	max int
}

// newAppPool builds the limiter. poolMax is the pool size; a positive
// reserved keeps that many connections out of reach of app sessions.
func newAppPool(perApp, reserved, poolMax int, wait time.Duration) *appPool {
	if wait <= 0 {
		wait = defaultPoolWait
	}
	p := &appPool{perApp: perApp, wait: wait, apps: map[string]*appSem{}}
	if reserved > 0 && poolMax > 0 {
		n := poolMax - reserved
		if n < 1 {
			n = 1
		}
		p.global = make(chan struct{}, n)
	}
	return p
}

// enabled reports whether the limiter restricts anything.
func (p *appPool) enabled() bool { return p != nil && (p.perApp > 0 || p.global != nil) }

// acquire takes one app slot, waiting at most until the deadline. release must
// be called exactly once.
func (p *appPool) acquire(ctx context.Context, appID string) (func(), error) {
	if !p.enabled() {
		return func() {}, nil
	}
	var sems []chan struct{}
	if p.global != nil {
		sems = append(sems, p.global)
	}
	if p.perApp > 0 {
		sems = append(sems, p.semFor(appID).ch)
	}
	wait := p.wait
	if dl, ok := ctx.Deadline(); ok {
		if d := time.Until(dl); d < wait {
			wait = d
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	taken := make([]chan struct{}, 0, len(sems))
	fail := func() (func(), error) {
		for i := len(taken) - 1; i >= 0; i-- {
			<-taken[i]
		}
		return nil, busyErr()
	}
	for _, ch := range sems {
		select {
		case ch <- struct{}{}:
			taken = append(taken, ch)
		case <-timer.C:
			return fail()
		case <-ctx.Done():
			return fail()
		}
	}
	return func() {
		for i := len(taken) - 1; i >= 0; i-- {
			<-taken[i]
		}
	}, nil
}

// semFor returns the per-app semaphore, rebuilding it when the limit changed.
// An app running under an older limit keeps its old semaphore until it drains;
// its slots are released normally, so this leaks nothing.
func (p *appPool) semFor(appID string) *appSem {
	p.mu.Lock()
	defer p.mu.Unlock()
	sem, ok := p.apps[appID]
	if !ok || sem.max != p.perApp {
		sem = &appSem{ch: make(chan struct{}, p.perApp), max: p.perApp}
		p.apps[appID] = sem
	}
	return sem
}

// busyErr is the 503 a caller sees when app traffic is at its limit. The
// header is set by the HTTP layer from RetryAfter.
func busyErr() *Error {
	e := codedErr(503, "pool_exhausted", "app is at its database concurrency limit; retry shortly")
	e.RetryAfter = 1
	return e
}

// pooledTx releases the app slot when the session ends, on commit or on
// rollback, whichever the caller reaches first.
type pooledTx struct {
	pgx.Tx
	release func()
	once    sync.Once
}

func (t *pooledTx) Commit(ctx context.Context) error {
	defer t.once.Do(t.release)
	return t.Tx.Commit(ctx)
}

func (t *pooledTx) Rollback(ctx context.Context) error {
	defer t.once.Do(t.release)
	return t.Tx.Rollback(ctx)
}
