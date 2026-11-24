package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestCellAdminOnInternalHost(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_admin_host")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	cfg.Cell.CellID = "test-cell"
	tok := "cell-admin-secret-token--------"
	sum := sha256.Sum256([]byte(tok))
	cfg.Cell.AdminTokenSHA256 = hex.EncodeToString(sum[:])
	svc := core.New(pool, st, cfg)
	srv := httptest.NewServer(New(svc).Handler())
	t.Cleanup(srv.Close)

	auth := func(path string) int {
		req := httptest.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, req)
		return rr.Code
	}
	for _, path := range []string{"/_cell/v1/health", "/_cell/v1/orgs", "/_cell/v1/meters"} {
		if c := auth(path); c != 200 {
			t.Fatalf("%s: %d", path, c)
		}
	}
	req := httptest.NewRequest(http.MethodGet, srv.URL+"/_cell/v1/health", nil)
	req.Host = "127.0.0.1:8080"
	rr := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, req)
	if rr.Code != 401 {
		t.Fatalf("no token: %d", rr.Code)
	}
	post := httptest.NewRequest(http.MethodPost, srv.URL+"/_cell/v1/session/handoff", strings.NewReader("t=x"))
	post.Host = "127.0.0.1:8080"
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, post)
	if rr.Code == 200 || rr.Code == 303 {
		t.Fatalf("handoff internal host: %d", rr.Code)
	}
}
