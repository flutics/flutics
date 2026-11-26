package cell

import (
	"crypto/ed25519"
	"testing"
	"time"
)

func TestOrgUserAssertionRoundTrip(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	tok, err := SignOrgUserAssertion("cell-a", priv, OrgUserAssertionClaims{
		Iss: "https://acme.cells.test", Aud: "https://login.flutics.test",
		Sub: "user-1", Email: "a@test", Org: "acme", OrgID: "00000000-0000-0000-0000-000000000001",
		CellID: "cell-a", Perms: []string{"billing:view"}, Jti: "jti-1",
		Iat: time.Now().Unix(), Exp: time.Now().Unix() + 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := VerifyOrgUserAssertion(tok, map[string]ed25519.PublicKey{"cell-a": pub}, "https://login.flutics.test", "billing:view", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if c.Org != "acme" || c.Sub != "user-1" {
		t.Fatalf("claims: %+v", c)
	}
}
