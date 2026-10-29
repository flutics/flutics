package server

import (
	"strings"
	"testing"
)

func TestAdminSettingsAndEventsOverHTTP(t *testing.T) {
	e := setup(t)
	owner, admin, member := e.login("owner"), e.login("admin"), e.login("member")
	path := "/api/v1/admin/settings/storage"
	if st := admin.do("GET", path, nil, nil); st != 403 {
		t.Fatalf("workspace admin reading instance settings: %d", st)
	}
	if st := member.do("PUT", path, map[string]any{"config": map[string]any{"kind": "local", "path": t.TempDir()}}, nil); st != 403 {
		t.Fatalf("member writing instance settings: %d", st)
	}
	var v struct {
		Source  string                    `json:"source"`
		Config  map[string]any            `json:"config"`
		Secrets map[string]map[string]any `json:"secrets"`
	}
	if st := owner.do("GET", path, nil, &v); st != 200 || v.Source != "env" || v.Config["kind"] != "postgres" {
		t.Fatalf("owner get: %d %+v", st, v)
	}
	if _, ok := v.Secrets["s3.secret_access_key"]; !ok {
		t.Fatalf("secret state missing: %+v", v)
	}
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	body := map[string]any{"config": map[string]any{"kind": "s3", "s3": map[string]any{"bucket": "x", "region": "us-east-1", "endpoint": "http://127.0.0.1:1",
		"path_style": true, "access_key_id": "AKIAWRITEONLY", "secret_access_key": "never-echoed"}}}
	if st := owner.do("POST", path+"/test", body, &res); st != 200 || res.OK || res.Error == "" {
		t.Fatalf("test unreachable s3: %d %+v", st, res)
	}
	if strings.Contains(res.Error, "never-echoed") {
		t.Fatalf("secret echoed in error: %s", res.Error)
	}
	if st := owner.do("PUT", path, body, nil); st != 422 {
		t.Fatalf("saving an unreachable backend: %d", st)
	}
	if st := member.do("PUT", "/api/v1/admin/settings/retention", map[string]any{"config": map[string]any{"events_days": 90}}, nil); st != 403 {
		t.Fatalf("member writing retention: %d", st)
	}
	if st := owner.do("PUT", "/api/v1/admin/settings/retention", map[string]any{"config": map[string]any{
		"events_days": 100, "webhook_deliveries_days": 40, "audit_days": 200,
	}}, nil); st != 200 {
		t.Fatalf("owner save retention: %d", st)
	}
	var ret struct {
		Source string         `json:"source"`
		Config map[string]any `json:"config"`
	}
	if st := owner.do("GET", "/api/v1/admin/settings/retention", nil, &ret); st != 200 || ret.Source != "settings" {
		t.Fatalf("get retention: %d %+v", st, ret)
	}

	if st := owner.do("GET", "/api/v1/admin/settings/nope", nil, nil); st != 404 {
		t.Fatalf("unknown key: %d", st)
	}

	// The event log is visible to workspace admins, not members.
	ws := "/api/v1/workspaces/ws-a"
	if st := member.do("GET", ws+"/events", nil, nil); st != 403 {
		t.Fatalf("member reading events: %d", st)
	}
	var evs []map[string]any
	if st := admin.do("GET", ws+"/events", nil, &evs); st != 200 {
		t.Fatalf("admin events: %d", st)
	}
	var meta map[string]any
	if st := admin.do("GET", ws+"/events/meta", nil, &meta); st != 200 {
		t.Fatalf("meta: %d", st)
	}
	if st := admin.do("GET", ws+"/events/00000000-0000-0000-0000-000000000000", nil, nil); st != 404 {
		t.Fatalf("missing event: %d", st)
	}
	var me map[string]any
	owner.do("GET", "/api/v1/me", nil, &me)
	if me["instance_admin"] != true {
		t.Fatalf("me.instance_admin: %v", me["instance_admin"])
	}
}
