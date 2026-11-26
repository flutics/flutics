package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCellAddUserCPFailsAfterLocalMemberExists(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal"}`))
	}))
	t.Cleanup(cpSrv.Close)
	e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
	e.svc.Cfg.Cell.CPAdminToken = "tok"

	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	var out map[string]any
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
		map[string]string{"email": "cp-500@example.com", "name": "Late fail"}, &out)
	if st != http.StatusMultiStatus {
		t.Fatalf("want 207 (member added, CP failed), got %d", st)
	}
	assertAddUserShape(t, out, true, true)
	steps, _ := out["steps"].(map[string]any)
	if steps["local_member"] != "ok" || steps["control_plane"] != "failed" {
		b, _ := json.Marshal(steps)
		t.Fatalf("steps %s", b)
	}
}

func TestCellAddUserCPFailureCases(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	tests := []struct {
		name       string
		cpStatus   int
		cpBody     string
		wantCPStep string
	}{
		{name: "cp_internal", cpStatus: 500, cpBody: `{"error":"internal"}`, wantCPStep: "failed"},
		{name: "cp_bad_json", cpStatus: 201, cpBody: `not-json`, wantCPStep: "failed"},
		{name: "cp_empty_link", cpStatus: 201, cpBody: `{"enrollment_url":""}`, wantCPStep: "failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.cpStatus)
				_, _ = w.Write([]byte(tc.cpBody))
			}))
			t.Cleanup(cpSrv.Close)
			e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
			e.svc.Cfg.Cell.CPAdminToken = "tok"

			hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
			email := strings.ReplaceAll(tc.name, "_", "-") + "@example.com"
			var out map[string]any
			st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
				map[string]string{"email": email, "name": tc.name}, &out)
			if st != http.StatusMultiStatus {
				t.Fatalf("status %d", st)
			}
			steps, _ := out["steps"].(map[string]any)
			if steps["control_plane"] != tc.wantCPStep {
				t.Fatalf("control_plane step %#v", steps["control_plane"])
			}
		})
	}
}

func TestCellAddUserRetryAfterCPFailure(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	var failOnce int
	cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failOnce++
		w.Header().Set("Content-Type", "application/json")
		if failOnce == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal"}`))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"enrollment_url":"https://login.test/enroll/retry"}`))
	}))
	t.Cleanup(cpSrv.Close)
	e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
	e.svc.Cfg.Cell.CPAdminToken = "tok"

	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	body := map[string]string{"email": "retry@example.com", "name": "Retry"}
	var first map[string]any
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf, body, &first)
	if st != http.StatusMultiStatus {
		t.Fatalf("first add: %d", st)
	}
	var second map[string]any
	st = cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf, body, &second)
	if st != http.StatusOK {
		t.Fatalf("retry add: %d", st)
	}
	if second["enrollment_url"] != "https://login.test/enroll/retry" {
		b, _ := json.Marshal(second)
		t.Fatalf("second response %s", b)
	}
	if failOnce != 2 {
		t.Fatalf("cp calls %d", failOnce)
	}
}

func TestAddUserHTTPStatus(t *testing.T) {
	if got := addUserHTTPStatus(true, false, nil); got != http.StatusCreated {
		t.Fatalf("created: %d", got)
	}
	if got := addUserHTTPStatus(false, true, nil); got != http.StatusOK {
		t.Fatalf("already member: %d", got)
	}
	if got := addUserHTTPStatus(true, false, []string{"warn"}); got != http.StatusMultiStatus {
		t.Fatalf("warnings: %d", got)
	}
	if got := addUserHTTPStatus(false, true, []string{"warn"}); got != http.StatusMultiStatus {
		t.Fatalf("already member with warnings: %d", got)
	}
}

func assertAddUserShape(t *testing.T, out map[string]any, wantAdded, wantWarnings bool) {
	t.Helper()
	if out["added"] != wantAdded {
		t.Fatalf("added %#v", out["added"])
	}
	if _, ok := out["steps"].(map[string]any); !ok {
		t.Fatal("missing steps")
	}
	warns, has := out["warnings"].([]any)
	if wantWarnings && (!has || len(warns) == 0) {
		t.Fatal("expected warnings")
	}
	if !wantWarnings && has && len(warns) > 0 {
		t.Fatal("unexpected warnings")
	}
}

func TestCpInviteWarning(t *testing.T) {
	msg := cpInviteWarning(500, errString("internal"))
	if !strings.Contains(msg, "User added") {
		t.Fatalf("msg %q", msg)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
