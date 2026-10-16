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
	if view["brand_name"] == nil {
		t.Fatalf("view: %+v", view)
	}
	if st := admin.do("PUT", base+"/branding", map[string]any{"brand_name": "Acme", "primary_color": "#112233"}, &view); st != 200 {
		t.Fatalf("put: %d", st)
	}
	if view["brand_name"] != "Acme" {
		t.Fatalf("put result: %+v", view)
	}
	var pub map[string]any
	if st := e.login("member").do("GET", "/api/v1/public/workspaces/ws-a/branding", nil, &pub); st != 200 {
		t.Fatalf("public: %d", st)
	}
	if pub["brand_name"] != "Acme" {
		t.Fatalf("public: %+v", pub)
	}
	member := e.login("member")
	if st := member.do("PUT", base+"/branding", map[string]any{"brand_name": "Nope"}, nil); st != 403 {
		t.Fatalf("member put: %d", st)
	}
}

func TestBrandingLogoUpload(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "logo.png")
	fw.Write([]byte{0x89, 0x50, 0x4e, 0x47})
	mw.Close()
	resp := admin.req("POST", "/api/v1/workspaces/ws-a/branding/logo", bytes.NewReader(buf.Bytes()), mw.FormDataContentType())
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("upload: %d", resp.StatusCode)
	}
}
