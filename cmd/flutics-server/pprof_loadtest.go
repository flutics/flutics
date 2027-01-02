//go:build loadtest

package main

import (
	"encoding/json"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime"
)

func init() {
	addr := os.Getenv("FLUTICS_LOADTEST_PPROF")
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
