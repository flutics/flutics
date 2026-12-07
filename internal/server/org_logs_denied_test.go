package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/opslog"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgOwnerCannotGETOperatorLogs(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_logs_denied")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	cfg.DisableRateLimit = true
	sum := sha256.Sum256([]byte("cell-admin-secret-token--------"))
	cfg.Cell.AdminTokenSHA256 = hex.EncodeToString(sum[:])
	e := &env{t: t, users: map[string]*core.User{}}
	mux := http.NewServeMux()
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	cfg.PublicURL = e.srv.URL
	cfg.ContentURL = "http://content.test"
	cfg.InsecureCookies = true
	e.svc = core.New(pool, st, cfg)
	e.svc.Limiter.Disabled = true
	s := New(e.svc)
	s.OperatorLogs = opslog.NewStore(pool, 7, nil)
	e.server = s
	mux.Handle("/", s.Handler())
	ctx := org.WithContext(ctx, org.DefaultID) // cell mode requires an org in context
	orgID, err := e.svc.DefaultOrgID(ctx)
	must(t, err)
	e.org = orgID
	u, err := e.svc.CreateUser(ctx, orgID, "owner@t.test", "owner", pw, "local", nil)
	must(t, err)
	e.users["owner"] = u
	ws, err := e.svc.CreateWorkspace(ctx, orgID, "WS", "ws-a", u.ID)
	must(t, err)
	e.wsA = ws
	must(t, e.svc.EnsureInstanceAdmins(ctx))

	e.host = "default.cells.test"
	owner := e.login("owner")
	resp := owner.req(http.MethodGet, "/_cell/v1/operator/logs", nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("org owner: %d", resp.StatusCode)
	}
}

func TestNoAPIRouteForOperatorLogs(t *testing.T) {
	e := setup(t)
	c := e.login("owner")
	if st := c.do("GET", "/api/v1/operator/logs", nil, nil); st != http.StatusNotFound {
		t.Fatalf("api route leak: %d", st)
	}
	if st := c.do("GET", "/api/v1/workspaces/ws-a/operator/logs", nil, nil); st != http.StatusNotFound {
		t.Fatalf("workspace api leak: %d", st)
	}
}
