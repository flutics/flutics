package cgroup

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MemoryLimit returns the cgroup v2/v1 memory limit in bytes, or (0, false) if unknown.
func MemoryLimit() (uint64, bool) {
	if v, ok := readUint("/sys/fs/cgroup/memory.max"); ok {
		return v, true
	}
	if v, ok := readUint("/sys/fs/cgroup/memory/memory.limit_in_bytes"); ok {
		return v, true
	}
	// host network: docker still mounts mem limit under the container id
	if cid := os.Getenv("HOSTNAME"); cid != "" {
		if v, ok := readUint(filepath.Join("/sys/fs/cgroup", cid, "memory.max")); ok {
			return v, true
		}
	}
	return 0, false
}

// MemoryUsage returns current cgroup memory usage in bytes, or (0, false).
func MemoryUsage() (uint64, bool) {
	if v, ok := readUint("/sys/fs/cgroup/memory.current"); ok {
		return v, true
	}
	if v, ok := readUint("/sys/fs/cgroup/memory/memory.usage_in_bytes"); ok {
		return v, true
	}
	if cid := os.Getenv("HOSTNAME"); cid != "" {
		if v, ok := readUint(filepath.Join("/sys/fs/cgroup", cid, "memory.current")); ok {
			return v, true
		}
	}
	return 0, false
}

func readUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(b))
	if s == "" || s == "max" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}