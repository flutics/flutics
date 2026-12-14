package marketplace

import (
	"context"
	"crypto/ed25519"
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
