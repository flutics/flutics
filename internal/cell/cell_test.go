package cell

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestVerifyHandoffJWS(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	kid := "k1"
	keysJSON, _ := json.Marshal(map[string]string{kid: base64.RawURLEncoding.EncodeToString(pub)})
	os.Setenv("FLUTICS_CP_PUBLIC_KEYS", string(keysJSON))
	keys, err := parseCPPublicKeys(string(keysJSON))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","kid":"k1"}`))
	payload, _ := json.Marshal(map[string]any{
		"iss": "https://login.flutics.com", "aud": "https://acme.cells.example.com",
		"sub": "00000000-0000-0000-0000-000000000099", "email": "u@example.com",
		"org": "acme", "org_id": "00000000-0000-0000-0000-000000000002",
		"iat": now.Unix(), "exp": now.Add(30 * time.Second).Unix(),
		"jti": "00000000-0000-0000-0000-000000000088",
	})
	pay := base64.RawURLEncoding.EncodeToString(payload)
	sigInput := hdr + "." + pay
	sig := ed25519.Sign(priv, []byte(sigInput))
	compact := sigInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	_, err = verifyHandoffJWS(compact, keys, "https://login.flutics.com", "https://acme.cells.example.com", now)
	if err != nil {
		t.Fatal(err)
	}
}

func TestCellOffReturns404(t *testing.T) {
	mux := http.NewServeMux()
	(&Admin{}).Mount(mux, false)
	req := httptest.NewRequest("GET", "/_cell/v1/health", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != 404 || !strings.Contains(rr.Body.String(), "not_found") {
		t.Fatalf("got %d %s", rr.Code, rr.Body.String())
	}
}
