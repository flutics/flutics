package auth

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ErrBusy means every password-hash slot is in use.
var ErrBusy = errors.New("password hashing is busy")

const defaultHashSlots = 2

var (
	hashSlots     = defaultHashSlots
	hashWait      = 3 * time.Second
	hashSem       chan struct{}
	hashSemMu     sync.Mutex
	hashRunning   atomic.Int32
	hashRunHook func(run func()) // tests only: wrap the argon2 body
)

// TestSetHashRunHook wraps each argon2 body (tests only).
func TestSetHashRunHook(h func(func())) { hashRunHook = h }

func init() {
	resetHashSem()
}

func resetHashSem() {
	hashSemMu.Lock()
	defer hashSemMu.Unlock()
	hashSem = make(chan struct{}, hashSlots)
}

// SetHashConcurrency sets concurrent argon2 operations (2–4 when serving). Call once at process startup.
func SetHashConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	hashSemMu.Lock()
	hashSlots = n
	hashSem = make(chan struct{}, n)
	hashSemMu.Unlock()
}

// SlotsFromMemoryCap picks hash concurrency from a container memory cap (bytes).
// Without a cap, use 4.
func SlotsFromMemoryCap(capBytes uint64) int {
	if capBytes == 0 {
		return 4
	}
	n := int(capBytes / (512 << 20))
	if n < 2 {
		n = 2
	}
	if n > 4 {
		n = 4
	}
	return n
}

// SetHashWait overrides the wait for a free slot (tests only).
func SetHashWait(d time.Duration) {
	hashWait = d
}

// hashRunningCount is how many argon2 runs are active (tests only).
func hashRunningCount() int {
	return int(hashRunning.Load())
}

func acquireHash(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hashSemMu.Lock()
	sem := hashSem
	hashSemMu.Unlock()
	timer := time.NewTimer(hashWait)
	defer timer.Stop()
	select {
	case sem <- struct{}{}:
		hashRunning.Add(1)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrBusy
	}
}

func releaseHash() {
	hashSemMu.Lock()
	sem := hashSem
	hashSemMu.Unlock()
	<-sem
	hashRunning.Add(-1)
}

func withHashSlot(ctx context.Context, run func()) error {
	if err := acquireHash(ctx); err != nil {
		return err
	}
	defer releaseHash()
	if hashRunHook != nil {
		hashRunHook(run)
	} else {
		run()
	}
	return nil
}