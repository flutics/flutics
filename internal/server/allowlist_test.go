package server

import "testing"

func TestAllowlistAPIRejectsMembers(t *testing.T) {
	e := setup(t)
	owner, admin, member := e.login("owner"), e.login("admin"), e.login("member")
	path := "/api/v1/workspaces/ws-a/allowlists"
	if st := member.do("GET", path, nil, nil); st != 403 {
		t.Fatalf("member get: %d", st)
	}
	if st := member.do("PUT", path+"/webhook", map[string]any{"entries": []string{"resultados.tse.jus.br"}}, nil); st != 403 {
		t.Fatalf("member put: %d", st)
	}
	if st := admin.do("PUT", "/api/v1/admin/allowlists/webhook", map[string]any{"scope": "instance", "entries": []string{"example.com"}}, nil); st != 403 {
		t.Fatalf("workspace admin instance put: %d", st)
	}

	var page struct {
		OrgSlug string `json:"org_slug"`
		Webhook struct {
			Env       []map[string]any `json:"env"`
			Workspace []map[string]any `json:"workspace"`
			Org       []map[string]any `json:"org"`
		} `json:"webhook"`
	}
	if st := admin.do("GET", path, nil, &page); st != 200 {
		t.Fatalf("admin get: %d", st)
	}
	if len(page.Webhook.Env) != 1 || page.Webhook.Env[0]["pattern"] != "127.0.0.1" || page.Webhook.Env[0]["source"] != "env" {
		t.Fatalf("env entries: %+v", page.Webhook.Env)
	}
	if st := admin.do("PUT", path+"/webhook", map[string]any{"entries": []string{"HTTPS://Resultados.TSE.jus.br/oficial", "not a host"}}, nil); st != 400 {
		t.Fatalf("bad entry: %d", st)
	}
	if st := admin.do("PUT", path+"/webhook", map[string]any{"entries": []string{"HTTPS://Resultados.TSE.jus.br/oficial"}}, &page); st != 200 {
		t.Fatalf("admin put: %d", st)
	}
	if len(page.Webhook.Workspace) != 1 || page.Webhook.Workspace[0]["pattern"] != "https://resultados.tse.jus.br/oficial" || page.Webhook.Workspace[0]["source"] != "workspace" {
		t.Fatalf("workspace entries: %+v", page.Webhook.Workspace)
	}
	if len(page.Webhook.Env) != 1 {
		t.Fatalf("env dropped: %+v", page.Webhook.Env)
	}

	if st := owner.do("PUT", "/api/v1/admin/allowlists/webhook", map[string]any{"scope": "org", "org": page.OrgSlug, "entries": []string{"*.example.com"}}, nil); st != 200 {
		t.Fatalf("org webhook put: %d", st)
	}
	if st := admin.do("GET", path, nil, &page); st != 200 || len(page.Webhook.Org) != 1 || page.Webhook.Org[0]["pattern"] != "*.example.com" {
		t.Fatalf("org webhook: %+v", page.Webhook)
	}
	if st := owner.do("PUT", "/api/v1/admin/allowlists/webhook", map[string]any{"scope": "org", "org": page.OrgSlug, "entries": []string{"localhost"}}, nil); st != 400 {
		t.Fatalf("org localhost: %d", st)
	}
	if st := admin.do("PUT", path+"/webhook", map[string]any{"entries": []string{"10.1.2.3"}}, nil); st != 400 {
		t.Fatalf("workspace private ip: %d", st)
	}
	if st := admin.do("PUT", path+"/egress", map[string]any{"entries": []string{"example.com"}}, nil); st != 400 {
		t.Fatalf("workspace egress: %d", st)
	}
	if st := owner.do("PUT", "/api/v1/admin/allowlists/egress", map[string]any{"scope": "org", "org": page.OrgSlug, "entries": []string{"example.com"}}, nil); st != 400 {
		t.Fatalf("org egress: %d", st)
	}
	if st := owner.do("PUT", "/api/v1/admin/allowlists/egress", map[string]any{"scope": "instance", "entries": []string{"example.com"}}, nil); st != 200 {
		t.Fatalf("instance egress: %d", st)
	}
	var again struct {
		Egress struct {
			Org       []map[string]any `json:"org"`
			Workspace []map[string]any `json:"workspace"`
			Instance  []map[string]any `json:"instance"`
		} `json:"egress"`
	}
	if st := admin.do("GET", path, nil, &again); st != 200 || len(again.Egress.Org) != 0 || len(again.Egress.Workspace) != 0 || len(again.Egress.Instance) != 1 || again.Egress.Instance[0]["pattern"] != "example.com" {
		t.Fatalf("instance egress page: %+v", again.Egress)
	}
	if st := member.do("PUT", "/api/v1/admin/allowlists/egress", map[string]any{"scope": "instance", "entries": []string{"example.com"}}, nil); st != 403 {
		t.Fatalf("member instance put: %d", st)
	}
	if st := owner.do("PUT", "/api/v1/admin/allowlists/webhook", map[string]any{"scope": "instance", "entries": []string{"hooks.example.com"}}, nil); st != 200 {
		t.Fatalf("instance put: %d", st)
	}
	if st := owner.do("PUT", "/api/v1/admin/allowlists/nope", map[string]any{"scope": "instance", "entries": []string{}}, nil); st != 404 {
		t.Fatalf("unknown kind: %d", st)
	}
	var inst struct {
		Webhook struct {
			Instance []map[string]any `json:"instance"`
		} `json:"webhook"`
	}
	if st := admin.do("GET", path, nil, &inst); st != 200 || len(inst.Webhook.Instance) != 1 || inst.Webhook.Instance[0]["pattern"] != "hooks.example.com" || inst.Webhook.Instance[0]["source"] != "instance" {
		t.Fatalf("instance entries: %+v", inst.Webhook.Instance)
	}
}
