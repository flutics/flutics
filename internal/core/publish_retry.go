package core

import (
	"context"
	"strings"
	"time"
)

const catalogConflictTries = 5

// catalogConflict reports that another publish changed the same Postgres catalog
// row, such as a role membership or a grant on a shared schema. Postgres has no
// own error code for it, and the transaction has been rolled back.
func catalogConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "tuple concurrently updated")
}

// retryCatalogConflict runs f again after a catalog conflict. A lock would avoid
// the conflict, but one long migration would then block every other workspace.
func retryCatalogConflict(ctx context.Context, f func(last bool) error) error {
	for try := 1; ; try++ {
		last := try == catalogConflictTries
		err := f(last)
		if last || !catalogConflict(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(10*try+int(time.Now().UnixNano()%30)) * time.Millisecond):
		}
	}
}
