package cell

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadow-platform/meadow/internal/org"
)

func TestHandoffMultiOrg(t *testing.T) {
	srv, _, svc, priv := cellHarness(t, true)
	ctx := org.WithSystem(t.Context())
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000020")
	betaID, _ := org.ParseID("00000000-0000-0000-0000-000000000021")
	sub := "00000000-0000-0000-0000-000000000099"
	for _, row := range []struct {
		id, slug string
	}{
		{acmeID.String(), "acme"},
		{betaID.String(), "beta"},
	} {
		if _, err := svc.DB.Exec(ctx, `insert into meadow.orgs (id, slug, name, status) values ($1,$2,$3,'active') on conflict do nothing`,
			row.id, row.slug, row.slug); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	post := func(host, slug, orgID, jti string) int {
		claims := map[string]any{
			"iss": "https://login.flutics.com", "aud": "https://" + host,
			"sub": sub, "email": "multi@example.com",
			"org": slug, "org_id": orgID,
			"iat": now.Unix(), "exp": now.Add(30 * time.Second).Unix(),
			"jti": jti,
		}
		r := httptest.NewRequest(http.MethodPost, srv.URL+"/_cell/v1/session/handoff", strings.NewReader("t="+signJWS(t, priv, claims)))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Host = host
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr.Code
	}
	if c := post("acme.cells.test", "acme", acmeID.String(), uuid.New().String()); c != 303 {
		t.Fatalf("acme: %d", c)
	}
	if c := post("beta.cells.test", "beta", betaID.String(), uuid.New().String()); c != 303 {
		t.Fatalf("beta after acme: %d", c)
	}
	if c := post("acme.cells.test", "acme", acmeID.String(), uuid.New().String()); c != 303 {
		t.Fatalf("acme after beta: %d", c)
	}
	jti := uuid.New().String()
	if c := post("beta.cells.test", "beta", betaID.String(), jti); c != 303 {
		t.Fatalf("beta for replay setup: %d", c)
	}
	if c := post("beta.cells.test", "beta", betaID.String(), jti); c != 401 {
		t.Fatalf("replay jti: %d", c)
	}
}
