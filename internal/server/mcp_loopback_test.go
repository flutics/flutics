package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLoopbackBoundsResponse(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 1
		if r.URL.Path == "/big" {
			n = mcpLoopbackMax>>20 + 1
		}
		for i := 0; i < n; i++ {
			if _, err := io.WriteString(w, big); err != nil {
				return
			}
		}
	})
	c := &http.Client{Transport: loopback{h: h, hdr: http.Header{}}}

	res, err := c.Get("http://flutics.internal/small")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(res.Body); len(b) != len(big) {
		t.Fatalf("small response truncated: %d bytes", len(b))
	}
	if res, err := c.Get("http://flutics.internal/big"); err == nil {
		res.Body.Close()
		t.Fatal("oversized response must fail")
	}
}
