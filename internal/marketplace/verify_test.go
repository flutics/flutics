package marketplace

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testKeys(priv ed25519.PrivateKey, kid string, extra map[string]ed25519.PublicKey) *KeySet {
	ks := NewKeySet("http://127.0.0.1", nil)
	m := map[string]ed25519.PublicKey{kid: priv.Public().(ed25519.PublicKey)}
	for k, v := range extra {
		m[k] = v
	}
	ks.SetKeysForTest(m)
	return ks
}

func TestVerifyBundle_good(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := testKeys(priv, "k1", nil)
	man := []byte("manifest: 1\nslug: demo\n")
	bun := []byte("console.log()")
	sha, sig := SignTestBundle(priv, "k1", man, bun)
	b := Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: "k1"}
	if err := VerifyBundle(context.Background(), ks, b); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyBundle_badSignature(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := testKeys(priv, "k1", nil)
	man, bun := []byte("m"), []byte("b")
	sha, _ := SignTestBundle(priv, "k1", man, bun)
	b := Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: "aaaa", Kid: "k1"}
	if err := VerifyBundle(context.Background(), ks, b); err != ErrBadSignature {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyBundle_unknownKid(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := testKeys(priv, "k1", nil)
	man, bun := []byte("m"), []byte("b")
	sha, sig := SignTestBundle(priv, "k1", man, bun)
	b := Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: "missing"}
	if err := VerifyBundle(context.Background(), ks, b); err != ErrUnknownKey {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyBundle_rotatedKey(t *testing.T) {
	_, oldPriv, _ := ed25519.GenerateKey(nil)
	_, newPriv, _ := ed25519.GenerateKey(nil)
	ks := testKeys(oldPriv, "k1", map[string]ed25519.PublicKey{
		"k2": newPriv.Public().(ed25519.PublicKey),
	})
	man, bun := []byte("manifest"), []byte("js")
	sha, sig := SignTestBundle(oldPriv, "k1", man, bun)
	b := Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: "k1"}
	if err := VerifyBundle(context.Background(), ks, b); err != nil {
		t.Fatal("old kid should verify while listed:", err)
	}
	ks.SetKeysForTest(map[string]ed25519.PublicKey{"k2": newPriv.Public().(ed25519.PublicKey)})
	if err := VerifyBundle(context.Background(), ks, b); err != ErrUnknownKey {
		t.Fatalf("want unknown kid after rotation, got %v", err)
	}
}

func TestVerifyBundle_shaMismatch(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := testKeys(priv, "k1", nil)
	man, bun := []byte("m"), []byte("b")
	sha, sig := SignTestBundle(priv, "k1", man, bun)
	b := Bundle{Manifest: man, Bundle: []byte("tampered"), SHA256: sha, Signature: sig, Kid: "k1"}
	if err := VerifyBundle(context.Background(), ks, b); err != ErrSHA256Mismatch {
		t.Fatalf("got %v", err)
	}
}

// Vector produced by the flutics-cloud implementation (seed = 32 zero bytes, kid k1) so a
// drift in the prefix or the canonical hash fails here instead of in production.
func TestVerifyBundle_cloudVector(t *testing.T) {
	pub, _ := base64.RawURLEncoding.DecodeString("O2onvM62pC1io6jQKm8Nc2UyFXcd4kOmOsBIoYtZ2ik")
	ks := NewKeySet("http://127.0.0.1", nil)
	ks.SetKeysForTest(map[string]ed25519.PublicKey{"k1": pub})
	b := Bundle{
		Manifest: []byte("slug: demo\n"), Bundle: []byte("js"), Kid: "k1",
		SHA256:    "d8485e9dca1d2bb6618bbcfa72a74a27f90e2421f91374a0a56f6178aa58396e",
		Signature: "ToRyb1COweNIINXXu-ycAhN4dSsp9omC0wMLgwQsbFf1p1J2llnnpFXoBtm-N5XXCNXzWc6QQNyCX0BRaDiXBg",
	}
	if err := VerifyBundle(context.Background(), ks, b); err != nil {
		t.Fatal(err)
	}
}

// Rotation through the real /marketplace/v1/keys fetch: a new kid is picked up by refetch,
// and a kid dropped from the served set stops verifying once the cache is refreshed.
func TestVerifyBundle_rotationViaKeysEndpoint(t *testing.T) {
	_, oldPriv, _ := ed25519.GenerateKey(nil)
	_, newPriv, _ := ed25519.GenerateKey(nil)
	served := map[string]ed25519.PublicKey{"k1": oldPriv.Public().(ed25519.PublicKey)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var out struct {
			Keys []keyEntry `json:"keys"`
		}
		for kid, pub := range served {
			out.Keys = append(out.Keys, keyEntry{Kid: kid, Alg: "EdDSA", PublicKey: base64.RawURLEncoding.EncodeToString(pub)})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	ks := NewKeySet(srv.URL, srv.Client())
	man, bun := []byte("m"), []byte("b")
	verify := func(priv ed25519.PrivateKey, kid string) error {
		sha, sig := SignTestBundle(priv, kid, man, bun)
		return VerifyBundle(context.Background(), ks, Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: kid})
	}
	if err := verify(oldPriv, "k1"); err != nil {
		t.Fatal(err)
	}
	served["k2"] = newPriv.Public().(ed25519.PublicKey)
	if err := verify(newPriv, "k2"); err != nil {
		t.Fatal("new kid should be fetched:", err)
	}
	delete(served, "k1")
	if err := verify(oldPriv, "k2"); err != ErrBadSignature {
		t.Fatalf("k2 key must not verify a k1 signature: %v", err)
	}
	ks.SetKeysForTest(nil) // expire the cache
	if err := verify(oldPriv, "k1"); err != ErrUnknownKey {
		t.Fatalf("retired kid: %v", err)
	}
}
