package server

import (
	"bytes"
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
