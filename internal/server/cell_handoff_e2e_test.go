package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
)

func TestHandoffFullHandlerE2EStyle(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_handoff_e2e")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cell.test"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.Cell.CellID = "e2e"
	cfg.InsecureCookies = true
	pub, priv, _ := ed25519.GenerateKey(nil)
	keys, _ := json.Marshal(map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)})
	cfg.Cell.CPPublicKeysJSON = string(keys)
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(t.Context())
	acmeID := uuid.New()
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active')`, acmeID.String()); err != nil {
		t.Fatal(err)
	}
	h := New(svc).Handler()
	now := time.Now()
	claims := map[string]any{
		"iss": cfg.Cell.CPIssuer, "aud": "https://acme.cell.test",
		"sub": uuid.New().String(), "email": "owner@example.com",
		"org": "acme", "org_id": acmeID.String(),
		"iat": now.Unix(), "exp": now.Add(60 * time.Second).Unix(),
		"jti": uuid.New().String(), "return": "/w/main/home",
	}
	jws := signHandoffJWS(priv, claims)
	body := "t=" + jws
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/_cell/v1/session/handoff", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Host = "acme.cell.test"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("handoff: %d %s", rr.Code, rr.Body.String())
	}
	if loc := rr.Header().Get("Location"); loc != "/w/main/home" {
		t.Fatalf("Location=%q", loc)
	}
}

func signHandoffJWS(priv ed25519.PrivateKey, claims map[string]any) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","kid":"k1"}`))
	payload, _ := json.Marshal(claims)
	pay := base64.RawURLEncoding.EncodeToString(payload)
	sigInput := hdr + "." + pay
	return sigInput + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(sigInput)))
}
