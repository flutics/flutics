package auth

import (
	"context"
	"errors"
	"time"
)

// ErrBusy means no password-hash slot became free in time.
var ErrBusy = errors.New("password hashing is busy")

// Each argon2id run holds 64 MiB, so only a few may run at once.
var (
	hashSem  = make(chan struct{}, 2)
	hashWait = 10 * time.Second
)

// SetHashLimit sets how many argon2id runs may be active at once and how long others wait for a slot.
// Call it once at startup, before anything hashes.
func SetHashLimit(slots int, wait time.Duration) {
	hashSem, hashWait = make(chan struct{}, slots), wait
}

// HashSlots picks the limit from the container's memory cap in bytes; 0 means no cap.
func HashSlots(capBytes uint64) int {
	if capBytes == 0 {
		return 4
	}
	return int(min(max(capBytes/(512<<20), 2), 4))
}

// withHashSlot runs fn in a slot. A waiting caller leaves when ctx ends; a running fn always finishes first,
// because argon2 cannot be interrupted and its memory stays in use until then.
func withHashSlot(ctx context.Context, fn func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sem := hashSem
	timer := time.NewTimer(hashWait)
	defer timer.Stop()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrBusy
	}
	// Both could be ready at once; never start for a caller that is gone.
	if err := ctx.Err(); err != nil {
		return err
	}
	fn()
	return nil
}
