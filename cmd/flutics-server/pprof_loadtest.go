//go:build loadtest

package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime"
)

// loadtestPprofListenAddr returns addr when FLUTICS_LOADTEST_PPROF is a loopback host:port.
func loadtestPprofListenAddr() string {
	addr := os.Getenv("FLUTICS_LOADTEST_PPROF")
	if addr == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		log.Printf("loadtest: FLUTICS_LOADTEST_PPROF invalid address %q: %v", addr, err)
		return ""
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		log.Printf("loadtest: FLUTICS_LOADTEST_PPROF must be loopback, got %q", host)
		return ""
	}
	return addr
}

func init() {
	addr := loadtestPprofListenAddr()
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/loadtest/stats", loadtestStats)
	mux.Handle("/", http.DefaultServeMux)
	go func() {
		log.Printf("loadtest: pprof and stats on http://%s", addr)
		log.Print(http.ListenAndServe(addr, mux))
	}()
}

func loadtestStats(w http.ResponseWriter, _ *http.Request) {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"heap_inuse":   ms.HeapInuse,
		"heap_live_gc": ms.HeapAlloc,
		"goroutines":   runtime.NumGoroutine(),
	})
}
