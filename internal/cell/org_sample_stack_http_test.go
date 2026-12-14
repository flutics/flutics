package cell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

func TestCellOrgSampleStackHTTP(t *testing.T) {
	srv, tok, svc, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000040")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	path := srv.URL + "/_cell/v1/orgs/acme-stack/sample-stack"
	body, _ := json.Marshal(PutOrgBody{ID: acmeID.String(), Name: "Acme Stack"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme-stack", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	if c := do(authReq("GET", path, "", nil)).Code; c != 401 {
		t.Fatalf("unauth get: %d", c)
	}
	if c := do(authReq("GET", path, tok, nil)).Code; c != 404 {
		t.Fatalf("no job yet: %d", c)
	}
	post := func(skip bool) sampleStackJobJSON {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"skip_inbox": skip})
		rr := do(authReq("POST", path, tok, b))
		if rr.Code != 200 {
			t.Fatalf("post: %d %s", rr.Code, rr.Body.String())
		}
		var j sampleStackJobJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	j1 := post(false)
	if j1.Status != "queued" || j1.SkipInbox {
		t.Fatalf("first job: %+v", j1)
	}
	j2 := post(true)
	if j2.Status != "queued" || j2.SkipInbox || j2.Log != j1.Log {
		t.Fatalf("repeat while queued: %+v vs %+v", j1, j2)
	}
	patch := func(status string, log string) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"status": status, "log": log})
		return do(authReq("PATCH", path, tok, b))
	}
	if rr := patch("done", ""); rr.Code != 409 || errCode(t, rr) != ErrJobActive {
		t.Fatalf("queued->done: %d %s", rr.Code, rr.Body.String())
	}
	rr := patch("running", "start")
	if rr.Code != 200 {
		t.Fatalf("running: %s", rr.Body.String())
	}
	var running sampleStackJobJSON
	_ = json.Unmarshal(rr.Body.Bytes(), &running)
	if running.Status != "running" || running.StartedAt == nil || !strings.Contains(running.Log, "start") {
		t.Fatalf("running body: %+v", running)
	}
	rr = patch("running", "progress")
	if rr.Code != 200 {
		t.Fatalf("running->running append: %d %s", rr.Code, rr.Body.String())
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &running)
	if running.Status != "running" || !strings.Contains(running.Log, "progress") {
		t.Fatalf("running append body: %+v", running)
	}
	rr = patch("done", "ok")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var done sampleStackJobJSON
	_ = json.Unmarshal(rr.Body.Bytes(), &done)
	if done.Status != "done" || done.FinishedAt == nil {
		t.Fatalf("done: %+v", done)
	}
	if c := do(authReq("GET", srv.URL+"/_cell/v1/orgs/missing-org/sample-stack", tok, nil)).Code; c != 404 {
		t.Fatalf("unknown org: %d", c)
	}

	// skip_inbox forced by Meta webhook secret on Default workspace.
	metaID, _ := org.ParseID("00000000-0000-0000-0000-000000000041")
	body, _ = json.Marshal(PutOrgBody{ID: metaID.String(), Name: "Meta Org"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/meta-org", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	sys := org.WithSystem(t.Context())
	o, err := svc.LookupOrgBySlug(sys, org.Slug("meta-org"))
	if err != nil {
		t.Fatal(err)
	}
	octx := org.WithContext(sys, o.ID)
	var wsID string
	if err := svc.DB.QueryRow(octx, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`,
		o.ID.String()).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	adminID := "00000000-0000-0000-0000-000000000099"
	if _, err := svc.DB.Exec(octx, `insert into flutics.users (id, org_id, email, name, password_hash, source, status)
		values ($1,$2,'meta@test','Meta','x','local','active') on conflict do nothing`, adminID, o.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PutWorkspaceSecret(octx, wsID, "meta_webhook", core.SecretPutInput{
		Value: []byte("verify-token"), Kind: "webhook_signing",
	}, adminID); err != nil {
		t.Fatal(err)
	}
	metaPath := srv.URL + "/_cell/v1/orgs/meta-org/sample-stack"
	b, _ := json.Marshal(map[string]any{"skip_inbox": false})
	rr = do(authReq("POST", metaPath, tok, b))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var forced sampleStackJobJSON
	_ = json.Unmarshal(rr.Body.Bytes(), &forced)
	if !forced.SkipInbox {
		t.Fatalf("expected skip_inbox from meta secret: %+v", forced)
	}

	// Meta account on Default workspace also forces skip_inbox.
	connID, _ := org.ParseID("00000000-0000-0000-0000-000000000042")
	body, _ = json.Marshal(PutOrgBody{ID: connID.String(), Name: "Conn Org"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/conn-org", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	o2, err := svc.LookupOrgBySlug(sys, org.Slug("conn-org"))
	if err != nil {
		t.Fatal(err)
	}
	octx2 := org.WithContext(sys, o2.ID)
	var ws2 string
	if err := svc.DB.QueryRow(octx2, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`,
		o2.ID.String()).Scan(&ws2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(octx2, `insert into flutics.meta_accounts (org_id, account_id, workspace_id) values ($1,$2,$3)`,
		o2.ID.String(), "acct-1", ws2); err != nil {
		t.Fatal(err)
	}
	connPath := srv.URL + "/_cell/v1/orgs/conn-org/sample-stack"
	rr = do(authReq("POST", connPath, tok, b))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &forced)
	if !forced.SkipInbox {
		t.Fatal("expected skip_inbox from meta connection")
	}

	// Stale running job is failed and a new job is queued.
	staleID, _ := org.ParseID("00000000-0000-0000-0000-000000000043")
	body, _ = json.Marshal(PutOrgBody{ID: staleID.String(), Name: "Stale Org"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/stale-org", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	o3, _ := svc.LookupOrgBySlug(sys, org.Slug("stale-org"))
	octx3 := org.WithContext(sys, o3.ID)
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := svc.DB.Exec(octx3, `insert into flutics.org_sample_stack_jobs
		(org_id, status, skip_inbox, log, started_at) values ($1,'running',false,'old',$2)`, o3.ID.String(), old); err != nil {
		t.Fatal(err)
	}
	stalePath := srv.URL + "/_cell/v1/orgs/stale-org/sample-stack"
	rr = do(authReq("POST", stalePath, tok, b))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var fresh sampleStackJobJSON
	_ = json.Unmarshal(rr.Body.Bytes(), &fresh)
	if fresh.Status != "queued" {
		t.Fatalf("expected new queued after stale: %+v", fresh)
	}
}
