package cpintegrations

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/cell"
)

func TestClientSignsBody(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := cell.VerifyOrgUserAssertion(tok, map[string]ed25519.PublicKey{"cell-a": pub}, "https://login.test", PermSource, time.Now())
		if err != nil {
			t.Error(err)
		}
		body, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(body)
		var payload struct {
			BodySHA256 string `json:"body_sha256"`
		}
		raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
		_ = json.Unmarshal(raw, &payload)
		if claims == nil || claims.CellID != "cell-a" || payload.BodySHA256 != hex.EncodeToString(sum[:]) {
			t.Error("assertion not bound to cell and body")
		}
		if r.URL.Path != "/integrations/github/source" {
			t.Error(r.URL.Path)
		}
		if strings.Contains(string(body), "gone") {
			w.WriteHeader(422)
			_, _ = io.WriteString(w, `{"error":"provider_rejected","provider_code":404}`)
			return
		}
		_, _ = io.WriteString(w, `{"sha":"abc"}`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{Origin: srv.URL, Audience: "https://login.test/", CellID: "cell-a", Key: priv}
	who := Caller{OrgSlug: "acme", OrgID: "id", UserID: "u"}
	var out struct{ SHA string }
	if err := c.Do(context.Background(), who, PermSource, "POST", "github", "source", map[string]string{"repo": "shop"}, &out); err != nil || out.SHA != "abc" {
		t.Fatal(out, err)
	}
	var refused *Error
	err := c.Do(context.Background(), who, PermSource, "POST", "github", "source", map[string]string{"repo": "gone"}, &out)
	if !errors.As(err, &refused) || refused.Code != "provider_rejected" || refused.ProviderCode != 404 {
		t.Fatal(err)
	}
	if err := (&Client{}).Do(context.Background(), who, PermSource, "GET", "github", "connections", nil, nil); err == nil {
		t.Fatal("unconfigured client sent a request")
	}
}
