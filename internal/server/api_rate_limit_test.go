package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/ratelimit"
)

func setupAnonymousPublicAppToken(t *testing.T, e *env) (token, queryPath string) {
	t.Helper()
	yamlOpen := strings.Replace(fixturePublicFormYAML, "  - id: ping\n    sql: select 1 as ok\n    allow_anonymous: true", "  - id: ping\n    sql: select 1 as ok\n    allow_external: true\n    allow_anonymous: true", 1)
	publishPublicForm(t, e, yamlOpen)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	tok, _, err := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", app.ID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	return tok, scopedAppAPI("ws-a", "fixture-public-form", "/queries/ping")
}

func (e *env) serveAPI(method, path, remote, bearer string, body map[string]any) int {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = remote
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Origin", e.srv.URL)
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	return rr.Code
}

func TestAnonymousAPIRateLimitPerIP(t *testing.T) {
	e := setup(t)
	tok, path := setupAnonymousPublicAppToken(t, e)
	e.svc.Limiter.Disabled = false
	e.svc.Cfg.DisableRateLimit = false
	mem := ratelimit.NewMemory()
	e.svc.Limiter.Backend = mem
	e.svc.Limiter.Fallback = mem

	ipA := "203.0.113.10:12345"
	ipB := "203.0.113.20:12345"
	keyA := apiRateLimitKey(&Principal{Kind: "app"}, ClientIP(mustRemoteReq(ipA), nil))
	keyB := apiRateLimitKey(&Principal{Kind: "app"}, ClientIP(mustRemoteReq(ipB), nil))
	if keyA == keyB {
		t.Fatalf("anonymous keys must differ by IP: %q", keyA)
	}
	for i := 0; i < 1200; i++ {
		if ok, err := mem.Allow(ctx, keyA, 1200, time.Minute); err != nil || !ok {
			t.Fatalf("prefill bucket %d: ok=%v err=%v", i, ok, err)
		}
	}
	if st := e.serveAPI(http.MethodPost, path, ipA, tok, map[string]any{}); st != http.StatusTooManyRequests {
		t.Fatalf("exhausted IP A: want 429, got %d", st)
	}
	if st := e.serveAPI(http.MethodPost, path, ipB, tok, map[string]any{}); st != http.StatusOK {
		t.Fatalf("fresh IP B: want 200, got %d", st)
	}
}

func TestUnauthenticatedDoesNotConsumeAPIRateLimit(t *testing.T) {
	e := setup(t)
	tok, path := setupAnonymousPublicAppToken(t, e)
	e.svc.Limiter.Disabled = false
	e.svc.Cfg.DisableRateLimit = false

	ip := "203.0.113.30:12345"
	for i := 0; i < 50; i++ {
		if st := e.serveAPI(http.MethodGet, "/api/v1/me", ip, "", nil); st != http.StatusUnauthorized {
			t.Fatalf("want 401, got %d", st)
		}
	}
	if st := e.serveAPI(http.MethodPost, path, ip, tok, map[string]any{}); st != http.StatusOK {
		t.Fatalf("after 401s anonymous app call should not be rate limited, got %d", st)
	}
}

func mustRemoteReq(remote string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	return r
}
