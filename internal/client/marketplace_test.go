package client

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishMarketplace(t *testing.T) {
	var auth, summary string
	var gotManifest bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/marketplace/v1/publish" {
			t.Errorf("path %s", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		_ = r.ParseMultipartForm(1 << 20)
		_, _, err := r.FormFile("manifest")
		gotManifest = err == nil
		summary = r.FormValue("summary")
		w.WriteHeader(201)
		w.Write([]byte(`{"version_id":"v1"}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flutics.yaml"), []byte("name: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := PublishMarketplace(srv.URL+"/", "flmp_tok", dir, MarketplaceOptions{Summary: "s"})
	if err != nil || out["version_id"] != "v1" {
		t.Fatalf("%v %v", out, err)
	}
	if auth != "Bearer flmp_tok" || !gotManifest || summary != "s" {
		t.Fatalf("auth=%q manifest=%v summary=%q", auth, gotManifest, summary)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		w.Write([]byte(`{"error":"duplicate_version"}`))
	}))
	defer bad.Close()
	if _, err := PublishMarketplace(bad.URL, "flmp_tok", dir, MarketplaceOptions{}); err == nil || err.Error() == "" {
		t.Fatal("want error")
	}
}

func TestPublishMarketplaceRejectsPlainHTTPAndRedirects(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "flutics.yaml"), []byte("name: x\n"), 0o600)
	if _, err := PublishMarketplace("http://example.com", "flmp_t", dir, MarketplaceOptions{}); err == nil {
		t.Fatal("plain http to a remote host must be refused")
	}
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer redir.Close()
	if _, err := PublishMarketplace(redir.URL, "flmp_t", dir, MarketplaceOptions{}); err == nil {
		t.Fatal("a redirect must not count as success")
	}
}
