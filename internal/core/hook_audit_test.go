package core

import (
	"encoding/json"
	"testing"
)

func TestAuditHookCallShapes(t *testing.T) {
	f := setup(t)
	f.s.AuditHookCall(ctx, f.wsA.ID, "hook-app", "ingest", 200, "", nil, 12)
	rowOutcome, actorKind, details, httpSt := latestHookCallAudit(t, f)
	if rowOutcome != "ok" || actorKind != "hook" || httpSt != nil {
		t.Fatalf("success: outcome=%q kind=%q http=%v", rowOutcome, actorKind, httpSt)
	}
	if details["outcome"] != "ok" || details["status"] != float64(200) || details["body_bytes"] != float64(12) {
		t.Fatalf("success meta: %#v", details)
	}

	f.s.AuditHookCall(ctx, f.wsA.ID, "hook-app", "ingest", 401, "invalid_signature", nil, 0)
	rowOutcome, _, details, httpSt = latestHookCallAudit(t, f)
	if rowOutcome != "denied" || httpSt == nil || *httpSt != 401 {
		t.Fatalf("denied: outcome=%q http=%v", rowOutcome, httpSt)
	}
	if details["reason"] != "invalid_signature" {
		t.Fatalf("reason: %#v", details)
	}
}

func latestHookCallAudit(t *testing.T, f *fixture) (rowOutcome, actorKind string, details map[string]any, httpStatus *int) {
	t.Helper()
	var raw []byte
	err := f.s.DB.QueryRow(ctx, `select outcome, actor_kind, details, http_status
		from flutics.audit_events where action = 'app.hook_call' and workspace_id = $1 order by id desc limit 1`, f.wsA.ID).
		Scan(&rowOutcome, &actorKind, &raw, &httpStatus)
	must(t, err)
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return rowOutcome, actorKind, details, httpStatus
}
