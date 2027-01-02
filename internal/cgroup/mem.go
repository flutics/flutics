// Package cgroup fits the server into its container's memory cap: it sets the Go memory limit and reports pressure.
package cgroup

import (
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Shares of the container's memory cap. The order matters: the Go runtime collects garbage before requests are
// capped, and requests are capped before they are refused. Otherwise garbage alone would refuse requests.
const (
	goShare     = 0.75 // GOMEMLIMIT
	busyShare   = 0.82 // cap concurrent requests
	refuseShare = 0.90 // refuse requests
)

const (
	refresh   = 50 * time.Millisecond
	freeEvery = 10 * time.Second
)

// Level is how close the container is to its memory cap.
type Level int

const (
	OK Level = iota
	Busy
	Full
)

// Pressure reads the container's memory use. The zero value is not usable; call Setup.
type Pressure struct {
	root  string
	limit uint64
	free  func()

	mu       sync.Mutex
	last     time.Time
	lastFree time.Time
	level    Level
}

// MemoryCap returns the container memory limit in bytes, or 0 when unknown or uncapped.
func MemoryCap() uint64 {
	if p := open("/sys/fs/cgroup"); p != nil {
		return p.limit
	}
	return 0
}

// Limit returns this pressure reader's memory cap in bytes.
func (p *Pressure) Limit() uint64 { return p.limit }

// Setup sets the Go memory limit from the container's cap, unless the operator set GOMEMLIMIT.
// It returns nil when there is no cap.
func Setup(log *slog.Logger) *Pressure {
	p := open("/sys/fs/cgroup")
	if p == nil {
		return nil
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(int64(float64(p.limit) * goShare))
	}
	log.Info("container memory cap found", "cap_bytes", p.limit, "gomemlimit_bytes", debug.SetMemoryLimit(-1))
	return p
}

func open(root string) *Pressure {
	limit, ok := readUint(root, "memory.max", "memory/memory.limit_in_bytes")
	// cgroup v1 reports "no cap" as a huge number.
	if !ok || limit < 32<<20 || limit > math.MaxInt64/2 {
		return nil
	}
	return &Pressure{root: root, limit: limit, free: debug.FreeOSMemory}
}

// Level returns the current memory level, read at most every 50 ms.
func (p *Pressure) Level() Level {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if now.Sub(p.last) < refresh {
		return p.level
	}
	p.last = now
	p.level = OK
	used, ok := p.used()
	if !ok {
		return p.level
	}
	switch share := float64(used) / float64(p.limit); {
	case share >= refuseShare:
		p.level = Full
	case share >= busyShare:
		p.level = Busy
	}
	// Refused requests allocate nothing, so no collection would start by itself: hand unused memory back.
	if p.level == Full && now.Sub(p.lastFree) >= freeEvery {
		p.lastFree = now
		go p.free()
	}
	return p.level
}

// used is the memory the kernel cannot take back. File cache counts toward the cap, but the kernel drops it
// before it kills anything.
func (p *Pressure) used() (uint64, bool) {
	total, ok := readUint(p.root, "memory.current", "memory/memory.usage_in_bytes")
	if !ok {
		return 0, false
	}
	stat, err := os.ReadFile(filepath.Join(p.root, "memory.stat"))
	prefix := ""
	if err != nil {
		stat, err = os.ReadFile(filepath.Join(p.root, "memory/memory.stat"))
		prefix = "total_"
	}
	if err != nil {
		return 0, false
	}
	var cache uint64
	for _, line := range strings.Split(string(stat), "\n") {
		k, v, _ := strings.Cut(line, " ")
		if k == prefix+"active_file" || k == prefix+"inactive_file" {
			n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			cache += n
		}
	}
	return total - min(cache, total), true
}

func readUint(root string, names ...string) (uint64, bool) {
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64) // "max" means no cap
		return v, err == nil
	}
	return 0, false
}
