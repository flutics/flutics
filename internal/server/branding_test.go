package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"testing"
)

func TestWorkspaceBrandingHTTP(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a"
	var view map[string]any
	if st := admin.do("GET", base+"/branding", nil, &view); st != 200 {
		t.Fatalf("get branding: %d", st)
	}
	if view["company_name"] == nil {
		t.Fatalf("view: %+v", view)
	}
	if st := admin.do("PUT", base+"/branding", map[string]any{"accent_color": "#112233"}, &view); st != 200 {
		t.Fatalf("put: %d", st)
	}
	if view["accent_color"] != "#112233" {
		t.Fatalf("put result: %+v", view)
	}
	var pub map[string]any
	if st := e.login("member").do("GET", "/api/v1/public/workspaces/ws-a/branding", nil, &pub); st != 200 {
		t.Fatalf("public: %d", st)
	}
	if pub["company_name"] == nil {
		t.Fatalf("public: %+v", pub)
	}
	member := e.login("member")
	if st := member.do("PUT", base+"/branding", map[string]any{"accent_color": "#ffffff"}, nil); st != 403 {
		t.Fatalf("member put: %d", st)
	}
	if st := admin.do("PUT", base+"/branding", map[string]any{"icon_url": "ftp://bad"}, nil); st != 400 {
		t.Fatalf("bad icon url: %d", st)
	}
}

func TestListAdminWorkspacesJSON(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var resp map[string]any
	if st := owner.do("GET", "/api/v1/admin/workspaces", nil, &resp); st != 200 {
		t.Fatalf("list: %d", st)
	}
	items, _ := resp["items"].([]any)
	if len(items) == 0 {
		t.Fatal("expected workspaces")
	}
	row, _ := items[0].(map[string]any)
	if row["id"] == nil || row["slug"] == nil || row["name"] == nil {
		t.Fatalf("expected lowercase json keys: %+v", row)
	}
}

func TestPublicBrandingBlocksCrossWorkspaceIcon(t *testing.T) {
	e := setup(t)
	ctx := ctx
	admin := e.login("admin")
	evil := "branding/" + e.wsB.ID + "/icon"
	must(t, e.svc.Store.Put(ctx, evil, []byte("leaked"), "image/png"))
	raw, _ := json.Marshal(map[string]string{"icon_key": evil})
	_, err := e.svc.DB.Exec(ctx, `update flutics.workspaces set branding = $2::jsonb where id = $1`, e.wsA.ID, raw)
	must(t, err)
	resp := e.anon().req("GET", "/api/v1/public/workspaces/ws-a/branding/icon", nil, "")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("cross-workspace icon: %d", resp.StatusCode)
	}
	_ = admin
}

func TestInstanceBrandingHTTP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	member := e.login("member")
	admin := e.login("admin")
	if st := member.do("GET", "/api/v1/admin/branding", nil, nil); st != 403 {
		t.Fatalf("member get instance branding: %d", st)
	}
	if st := admin.do("GET", "/api/v1/admin/branding", nil, nil); st != 403 {
		t.Fatalf("workspace admin get instance branding: %d", st)
	}
	if st := member.do("PUT", "/api/v1/admin/branding", map[string]any{"company_name": "Nope"}, nil); st != 403 {
		t.Fatalf("member put instance branding: %d", st)
	}
	if st := admin.do("PUT", "/api/v1/admin/branding", map[string]any{"company_name": "Nope"}, nil); st != 403 {
		t.Fatalf("workspace admin put instance branding: %d", st)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "logo.png")
	fw.Write([]byte{0x89, 0x50, 0x4e, 0x47})
	mw.Close()
	resp := admin.req("POST", "/api/v1/admin/branding/logo", bytes.NewReader(buf.Bytes()), mw.FormDataContentType())
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("workspace admin upload instance logo: %d", resp.StatusCode)
	}
	var view map[string]any
	if st := owner.do("PUT", "/api/v1/admin/branding", map[string]any{"company_name": "Acme Corp", "primary_color": "#112233"}, &view); st != 200 {
		t.Fatalf("put instance branding: %d", st)
	}
	if view["company_name"] != "Acme Corp" {
		t.Fatalf("view: %+v", view)
	}
	if st := owner.do("PUT", "/api/v1/admin/branding", map[string]any{"primary_color": "bad"}, nil); st != 400 {
		t.Fatalf("bad color: %d", st)
	}
	var pub map[string]any
	if st := e.anon().do("GET", "/api/v1/public/branding", nil, &pub); st != 200 {
		t.Fatalf("public branding: %d", st)
	}
	if pub["company_name"] != "Acme Corp" {
		t.Fatalf("public: %+v", pub)
	}
	var me map[string]any
	if st := owner.do("GET", "/api/v1/me", nil, &me); st != 200 {
		t.Fatalf("me: %d", st)
	}
	if me["branding"] == nil {
		t.Fatalf("me missing branding: %+v", me)
	}
}

func TestPublicBrandingLogoAfter172Upgrade(t *testing.T) {
	e := setup(t)
	ctx := ctx
	legacyKey := "branding/" + e.wsA.ID + "/logo"
	must(t, e.svc.Store.Put(ctx, legacyKey, []byte("logo-bytes"), "image/png"))
	raw := `{"logo_key":"` + legacyKey + `","company_name":"Co"}`
	_, err := e.svc.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_at) values ('branding',$1::jsonb,now())
		on conflict (key) do update set config = excluded.config`, raw)
	must(t, err)
	must(t, e.svc.MigrateInstanceBrandingAssets(ctx))
	var pub map[string]any
	if st := e.anon().do("GET", "/api/v1/public/branding", nil, &pub); st != 200 {
		t.Fatalf("public branding: %d", st)
	}
	if pub["logo_url"] == nil || pub["logo_url"] == "" {
		t.Fatalf("expected logo_url advertised: %+v", pub)
	}
	resp := e.anon().req("GET", "/api/v1/public/branding/logo", nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("public logo asset: %d", resp.StatusCode)
	}
}

func TestBrandingLogoUpload(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "icon.png")
	fw.Write([]byte{0x89, 0x50, 0x4e, 0x47})
	mw.Close()
	resp := admin.req("POST", "/api/v1/workspaces/ws-a/branding/icon", bytes.NewReader(buf.Bytes()), mw.FormDataContentType())
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
}
