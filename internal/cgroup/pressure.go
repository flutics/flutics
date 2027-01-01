package cgroup

import (
	"sync"
	"time"
)

// Pressure reports cgroup memory pressure for load shedding.
type Pressure struct {
	Threshold float64 // usage/limit; default 0.88
	refresh   time.Duration

	mu        sync.Mutex
	last      time.Time
	limit     uint64
	usage     uint64
	limitOK   bool
	usageOK   bool
}

func (p *Pressure) frac() float64 {
	if p == nil {
		return 0
	}
	if p.Threshold <= 0 {
		p.Threshold = 0.88
	}
	if p.refresh <= 0 {
		p.refresh = 50 * time.Millisecond
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.last) >= p.refresh {
		p.limit, p.limitOK = MemoryLimit()
		p.usage, p.usageOK = MemoryUsage()
		p.last = time.Now()
	}
	if !p.limitOK || !p.usageOK || p.limit == 0 {
		return 0
	}
	return float64(p.usage) / float64(p.limit)
}

// Frac returns the latest usage/limit ratio (0 when unknown).
func (p *Pressure) Frac() float64 {
	return p.frac()
}

// Over returns true when memory usage is above the threshold.
func (p *Pressure) Over() bool {
	return p.frac() >= p.Threshold
}