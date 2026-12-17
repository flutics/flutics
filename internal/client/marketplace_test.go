package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestPublishMarketplaceBundleUnlistedAndFilePath(t *testing.T) {
	var gotUnlisted bool
	var bundleField bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		f, _, err := r.FormFile("manifest")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		if !strings.Contains(string(b), "kind: bundle") {
			t.Fatalf("manifest %q", b)
		}
		_, _, err = r.FormFile("bundle")
		bundleField = err == nil
		gotUnlisted = r.FormValue("unlisted") == "true"
		w.WriteHeader(201)
		w.Write([]byte(`{"version_id":"bv1"}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	manPath := filepath.Join(dir, "flutics-bundle.yaml")
	os.WriteFile(manPath, []byte("manifest: 1\nkind: bundle\nslug: s\nversion: 1.0.0\napps:\n  - a/b@1.0.0\n"), 0o600)
	out, err := PublishMarketplace(srv.URL, "flmp_tok", manPath, MarketplaceOptions{Unlisted: true})
	if err != nil || out["version_id"] != "bv1" || bundleField || !gotUnlisted {
		t.Fatalf("out=%v err=%v bundle=%v unlisted=%v", out, err, bundleField, gotUnlisted)
	}
	dir2 := t.TempDir()
	os.WriteFile(filepath.Join(dir2, "flutics-bundle.yaml"), []byte("kind: bundle\n"), 0o600)
	if _, err := PublishMarketplace(srv.URL, "flmp_t", dir2, MarketplaceOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveMarketplaceManifest(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := ResolveMarketplaceManifest(dir); err == nil {
		t.Fatal("want error")
	}
	os.WriteFile(filepath.Join(dir, "flutics-bundle.yaml"), []byte("x"), 0o600)
	_, b, err := ResolveMarketplaceManifest(dir)
	if err != nil || string(b) != "x" {
		t.Fatalf("%v %q", err, b)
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
