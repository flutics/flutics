package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/cpbilling"
)

func billingTestEnv(t *testing.T) (*env, *httptest.Server) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	seed := priv.Seed()
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/org/v1/orgs/default/billing" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(cpbilling.Summary{Managed: true, Plan: nil, Usage: cpbilling.Usage{WindowDays: 30}})
		case http.MethodPatch:
			_ = json.NewEncoder(w).Encode(cpbilling.Summary{Managed: true, Plan: &cpbilling.Plan{Name: "starter", Status: "active"}})
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(cp.Close)
	e := setup(t)
	e.svc.Cfg.Cell = config.Cell{
		Mode:                true,
		ManagedPolicy:       config.ManagedPolicyOperator,
		CellID:              "cell-test",
		BaseDomain:          "cells.test",
		CPIssuer:            "https://login.flutics.test",
		CPOrgOrigin:         cp.URL,
		BillingAssertionKey: base64.RawURLEncoding.EncodeToString(seed),
	}
	_ = pub
	e.host = "default.cells.test"
	// The org middleware captures the base domain when the handler is built.
	e.srv.Config.Handler = e.server.Handler()
	return e, cp
}

func TestOrgBillingMemberForbidden(t *testing.T) {
	e, _ := billingTestEnv(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/org/billing", nil, nil); st != 403 {
		t.Fatalf("member GET billing: %d want 403", st)
	}
	if st := member.do("PATCH", "/api/v1/org/billing", map[string]any{"plan_name": "x"}, nil); st != 403 {
		t.Fatalf("member PATCH billing: %d want 403", st)
	}
}

func TestOrgBillingAdminGetPatchForbidden(t *testing.T) {
	e, _ := billingTestEnv(t)
	admin := e.login("admin")
	if st := admin.do("GET", "/api/v1/org/billing", nil, nil); st != 200 {
		t.Fatalf("admin GET billing: %d want 200", st)
	}
	if st := admin.do("PATCH", "/api/v1/org/billing", map[string]any{"plan_name": "starter"}, nil); st != 403 {
		t.Fatalf("admin PATCH billing: %d want 403", st)
	}
}

func TestOrgBillingOwnerPatch(t *testing.T) {
	e, _ := billingTestEnv(t)
	owner := e.login("owner")
	if st := owner.do("GET", "/api/v1/org/billing", nil, nil); st != 200 {
		t.Fatalf("owner GET billing: %d want 200", st)
	}
	if st := owner.do("PATCH", "/api/v1/org/billing", map[string]any{"plan_name": "starter"}, nil); st != 200 {
		t.Fatalf("owner PATCH billing: %d want 200", st)
	}
}

func TestOrgBillingHiddenWhenSelfHosted(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	if st := owner.do("GET", "/api/v1/org/billing", nil, nil); st != 404 {
		t.Fatalf("self-host GET billing: %d want 404", st)
	}
}

func TestOrgBillingHiddenWhenCellSelfPolicy(t *testing.T) {
	e := setup(t)
	e.svc.Cfg.Cell = config.Cell{Mode: true, BaseDomain: "cells.test", ManagedPolicy: config.ManagedPolicySelf}
	e.host = "default.cells.test"
	e.srv.Config.Handler = e.server.Handler()
	owner := e.login("owner")
	if st := owner.do("GET", "/api/v1/org/billing", nil, nil); st != 404 {
		t.Fatalf("cell self-policy GET billing: %d want 404", st)
	}
}
