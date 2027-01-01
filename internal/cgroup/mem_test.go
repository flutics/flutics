package cgroup

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOpenNeedsARealCap(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no files":   {},
		"v2 no cap":  {"memory.max": "max"},
		"v1 no cap":  {"memory/memory.limit_in_bytes": "9223372036854771712"},
		"tiny value": {"memory.max": "1024"},
	} {
		root := t.TempDir()
		write(t, root, files)
		if open(root) != nil {
			t.Errorf("%s: want no pressure reader", name)
		}
	}
}

func TestLevel(t *testing.T) {
	const mib = 1 << 20
	for _, tc := range []struct {
		name        string
		used, cache int // MiB of a 1000 MiB cap
		want        Level
	}{
		{"garbage up to the Go limit is fine", 800, 0, OK},
		{"busy", 830, 0, Busy},
		{"full", 910, 0, Full},
		{"file cache does not count", 1000, 600, OK},
	} {
		v2, v1 := t.TempDir(), t.TempDir()
		half := tc.cache / 2 * mib
		write(t, v2, map[string]string{
			"memory.max": fmt.Sprint(1000 * mib), "memory.current": fmt.Sprint(tc.used * mib),
			"memory.stat": fmt.Sprintf("anon 1\ninactive_file %d\nactive_file %d", half, half),
		})
		write(t, v1, map[string]string{
			"memory/memory.limit_in_bytes": fmt.Sprint(1000 * mib), "memory/memory.usage_in_bytes": fmt.Sprint(tc.used * mib),
			"memory/memory.stat": fmt.Sprintf("inactive_file 1\ntotal_inactive_file %d\ntotal_active_file %d", half, half),
		})
		for v, root := range map[string]string{"v2": v2, "v1": v1} {
			p := open(root)
			freed := make(chan struct{}, 1)
			p.free = func() { freed <- struct{}{} }
			if got := p.Level(); got != tc.want {
				t.Errorf("%s (%s): level %d, want %d", tc.name, v, got, tc.want)
			}
			if tc.want == Full {
				select {
				case <-freed:
				case <-time.After(5 * time.Second):
					t.Errorf("%s (%s): memory was not handed back", tc.name, v)
				}
			}
		}
	}
}
