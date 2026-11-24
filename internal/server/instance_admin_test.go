package server

import "testing"

func TestInstanceAdminRBAC(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	outsider := e.login("outsider")
	admin := e.login("admin")
	cases := []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/v1/admin/branding", nil},
		{"PUT", "/api/v1/admin/branding", map[string]any{"company_name": "x"}},
		{"GET", "/api/v1/admin/secrets", nil},
		{"GET", "/api/v1/admin/workspaces", nil},
		{"GET", "/api/v1/admin/instance-admins", nil},
	}
	for _, tc := range cases {
		if st := outsider.do(tc.method, tc.path, tc.body, nil); st != 403 {
			t.Fatalf("outsider %s %s: %d", tc.method, tc.path, st)
		}
	}
	if st := owner.do("GET", "/api/v1/admin/branding", nil, nil); st != 200 {
		t.Fatalf("instance admin owner: %d", st)
	}
	if st := admin.do("GET", "/api/v1/admin/branding", nil, nil); st != 403 {
		t.Fatalf("workspace admin only: %d", st)
	}
	base := "/api/v1/admin/workspaces/" + e.wsA.ID + "/secrets"
	if st := outsider.do("GET", base, nil, nil); st != 403 {
		t.Fatalf("outsider cross-workspace secrets: %d", st)
	}
}

func TestInstanceAdminGrantRevoke(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	if st := owner.do("DELETE", "/api/v1/admin/instance-admins/"+e.users["owner"].ID, nil, nil); st != 409 {
		t.Fatalf("revoke last admin: %d", st)
	}
	if st := owner.do("POST", "/api/v1/admin/instance-admins", map[string]any{"user_id": "not-a-uuid"}, nil); st != 400 {
		t.Fatalf("grant bad uuid: %d", st)
	}
	if st := owner.do("DELETE", "/api/v1/admin/instance-admins/not-a-uuid", nil, nil); st != 400 {
		t.Fatalf("revoke bad uuid: %d", st)
	}
	if st := owner.do("POST", "/api/v1/admin/instance-admins", map[string]any{"user_id": "00000000-0000-0000-0000-000000000099"}, nil); st != 404 {
		t.Fatalf("grant unknown user: %d", st)
	}
	if st := owner.do("POST", "/api/v1/admin/instance-admins", map[string]any{"user_id": e.users["admin"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}
	if st := owner.do("DELETE", "/api/v1/admin/instance-admins/"+e.users["admin"].ID, nil, nil); st != 200 {
		t.Fatalf("revoke non-last: %d", st)
	}
	var grantAudit int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'instance_admin.grant' and target_id = $1`, e.users["admin"].ID).Scan(&grantAudit); err != nil || grantAudit < 1 {
		t.Fatalf("grant audit: err=%v n=%d", err, grantAudit)
	}
	var revokeAudit int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'instance_admin.revoke' and target_id = $1`, e.users["admin"].ID).Scan(&revokeAudit); err != nil || revokeAudit < 1 {
		t.Fatalf("revoke audit: err=%v n=%d", err, revokeAudit)
	}
}
