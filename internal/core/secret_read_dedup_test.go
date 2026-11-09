package core

import (
	"context"
	"testing"
	"time"
)

// The read-deduplication window is bounded: repeated reads inside it are audited
// once, and entries past it are dropped instead of accumulating for the life of
// the process.
func TestSecretReadDedupPrunesExpiredEntries(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	secretReadMu.Lock()
	secretReadDedup = map[string]time.Time{"stale|old|email|gone": time.Now().Add(-2 * secretReadWindow)}
	secretReadSweptAt = time.Time{}
	secretReadMu.Unlock()
	t.Cleanup(func() {
		secretReadMu.Lock()
		secretReadDedup = map[string]time.Time{}
		secretReadSweptAt = time.Time{}
		secretReadMu.Unlock()
	})

	f.s.auditSecretRead(ctx, f.wsA.ID, "workspace", "smtp_sig", "email", "app-a")

	secretReadMu.Lock()
	defer secretReadMu.Unlock()
	if _, ok := secretReadDedup["stale|old|email|gone"]; ok {
		t.Fatal("an entry older than the window must be pruned")
	}
	if _, ok := secretReadDedup["workspace|smtp_sig|email|app-a"]; !ok {
		t.Fatal("the read just recorded must be remembered")
	}
}
