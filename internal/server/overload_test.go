package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/cgroup"
)

func TestAdmit(t *testing.T) {
	level := cgroup.Busy
	s := &Server{MemLevel: func() cgroup.Level { return level }}
	try := func(path string) (func(), bool) { return s.admit(httptest.NewRequest(http.MethodGet, path, nil)) }

	for range busyRequests { // open streams take no slot
		if _, ok := try("/api/v1/w/ops/apps/sales/realtime"); !ok {
			t.Fatal("stream refused while busy")
		}
	}
	var done []func()
	for i := range busyRequests {
		d, ok := try("/api/v1/me")
		if !ok {
			t.Fatalf("request %d refused below the cap", i)
		}
		done = append(done, d)
	}
	if _, ok := try("/api/v1/me"); ok {
		t.Error("request above the cap was let in")
	}
	done[0]()
	d, ok := try("/api/v1/me")
	if !ok {
		t.Error("a finished request did not free its slot")
	}
	d()
	for _, d := range done[1:] {
		d()
	}
	if n := s.inflight.Load(); n != 0 {
		t.Errorf("inflight = %d, want 0", n)
	}

	level = cgroup.Full
	for path, want := range map[string]bool{"/api/v1/me": false, "/api/v1/w/ops/apps/sales/realtime": false, "/healthz": true, "/readyz": true, "/metrics": true} {
		if _, ok := try(path); ok != want {
			t.Errorf("full: %s admitted = %v, want %v", path, ok, want)
		}
	}
}
