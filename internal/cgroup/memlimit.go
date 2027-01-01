package cgroup

import (
	"log/slog"
	"runtime/debug"
)

// ApplyGoMemoryLimit sets the Go runtime memory limit from the cgroup cap.
// softFrac is the fraction of the cgroup limit reserved for the runtime (default 90%).
func ApplyGoMemoryLimit(softFrac float64) (limit, applied uint64) {
	if softFrac <= 0 || softFrac > 1 {
		softFrac = 0.9
	}
	lim, ok := MemoryLimit()
	if !ok || lim < 32<<20 {
		return 0, 0
	}
	applied = uint64(float64(lim) * softFrac)
	debug.SetMemoryLimit(int64(applied))
	slog.Info("cgroup memory limit applied for Go runtime", "cgroup_bytes", lim, "gomemlimit_bytes", applied)
	return lim, applied
}