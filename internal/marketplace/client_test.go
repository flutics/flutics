package marketplace

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestClientListAndBundle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	man := []byte("manifest: 1\nslug: x\n")
	bun := []byte("js")
	sha, sig := SignTestBundle(priv, "k1", man, bun)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /marketplace/v1/listings", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "crm" {
			http.Error(w, "bad q", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(ListingsResult{Listings: []ListingCard{{Publisher: "acme", Slug: "crm", Name: "CRM"}}})
	})
	mux.HandleFunc("GET /marketplace/v1/keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "alg": "EdDSA", "public_key": base64.RawURLEncoding.EncodeToString(pub),
		}}})
	})
	mux.HandleFunc("GET /marketplace/v1/listings/acme/crm/versions/1.0.0/bundle", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"manifest": string(man), "bundle_b64": base64.StdEncoding.EncodeToString(bun),
			"sha256": sha, "signature": sig, "kid": "k1",
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"q": {"crm"}}
	res, err := c.ListListings(context.Background(), q)
	if err != nil || len(res.Listings) != 1 {
		t.Fatalf("list: %v %+v", err, res)
	}
	b, err := c.DownloadBundle(context.Background(), "acme", "crm", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyBundle(context.Background(), c.Keys, b); err != nil {
		t.Fatal(err)
	}
}

func TestNewClientRejectsInsecureRemote(t *testing.T) {
	if _, err := NewClient("http://evil.example"); err == nil {
		t.Fatal("expected error")
	}
}
