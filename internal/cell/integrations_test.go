package cell

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

const eventsOrg = "00000000-0000-0000-0000-000000000030"

func eventsHarness(t *testing.T, handlers map[string]IntegrationHandler) (http.Handler, *core.Service, ed25519.PrivateKey) {
	t.Helper()
	_, _, svc, priv := cellHarness(t, true)
	if _, err := svc.DB.Exec(org.WithSystem(t.Context()), `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','acme','active') on conflict do nothing`, eventsOrg); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Admin{Svc: svc, Integrations: handlers}).Mount(mux, true)
	return mux, svc, priv
}

func signRequest(priv ed25519.PrivateKey, typ string, claims map[string]any) string {
	h, _ := json.Marshal(map[string]string{"alg": "EdDSA", "kid": "k1", "typ": typ})
	p, _ := json.Marshal(claims)
	seg := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	return seg + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(seg)))
}

func TestIntegrationEvents(t *testing.T) {
	var got []string
	var fail error
	h, _, priv := eventsHarness(t, map[string]IntegrationHandler{
		"github": func(ctx context.Context, id org.ID, d IntegrationDelivery) error {
			if in, ok := org.FromContext(ctx); !ok || in != id || id.String() != eventsOrg {
				t.Error("handler not scoped to the org")
			}
			got = append(got, d.DeliveryID)
			return fail
		},
	})
	body := `{"provider":"github","org":"acme","org_id":"` + eventsOrg + `","account_id":"30","delivery_id":"d1","event":{}}`
	claims := func(b string) map[string]any {
		sum := sha256.Sum256([]byte(b))
		now := time.Now().Unix()
		return map[string]any{"iss": "https://login.flutics.com", "aud": "cell:test-cell", "cell_id": "test-cell", "org": "acme",
			"org_id": eventsOrg, "body_sha256": hex.EncodeToString(sum[:]), "iat": now, "exp": now + 60, "jti": uuid.NewString()}
	}
	post := func(token, b string) int {
		r := httptest.NewRequest(http.MethodPost, "/_cell/v1/integrations/events", strings.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Code
	}
	good := signRequest(priv, typCellRequest, claims(body))
	if code := post(good, body); code != 204 {
		t.Fatalf("good: %d", code)
	}
	if code := post(good, body); code != 401 {
		t.Fatalf("replay: %d", code)
	}
	_, other, _ := ed25519.GenerateKey(nil)
	bad := map[string]string{
		"wrong key":    signRequest(other, typCellRequest, claims(body)),
		"wrong type":   signRequest(priv, "JWT", claims(body)),
		"changed body": signRequest(priv, typCellRequest, claims(body+" ")),
		"no token":     "",
	}
	for name, change := range map[string][2]any{
		"audience": {"aud", "cell:other"}, "cell": {"cell_id", "other"}, "issuer": {"iss", "https://evil.test"},
		"expired": {"exp", time.Now().Unix() - 120}, "long": {"exp", time.Now().Unix() + 600},
		"claim org": {"org", "globex"}, "no jti": {"jti", ""},
	} {
		c := claims(body)
		c[change[0].(string)] = change[1]
		bad[name] = signRequest(priv, typCellRequest, c)
	}
	for name, tok := range bad {
		if code := post(tok, body); code != 401 {
			t.Errorf("%s: %d", name, code)
		}
	}
	// A consistent request for an org id that does not own the slug.
	foreign := strings.Replace(body, eventsOrg, uuid.Nil.String(), 1)
	c := claims(foreign)
	c["org_id"] = uuid.Nil.String()
	if code := post(signRequest(priv, typCellRequest, c), foreign); code != 403 {
		t.Errorf("foreign org id: %d", code)
	}
	unknown := strings.Replace(body, `"github"`, `"meta"`, 1)
	if code := post(signRequest(priv, typCellRequest, claims(unknown)), unknown); code != 501 {
		t.Errorf("provider without handler: %d", code)
	}
	fail = errors.New("db down")
	if code := post(signRequest(priv, typCellRequest, claims(body)), body); code != 500 {
		t.Errorf("handler failure: %d", code)
	}
	if len(got) != 2 {
		t.Fatalf("handled %v", got)
	}
}
