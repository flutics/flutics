package orgdek

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/flutics/flutics/internal/auth"
	"github.com/google/uuid"
)

func TestWrapUnwrapDEK(t *testing.T) {
	kek, err := EphemeralKEK()
	if err != nil {
		t.Fatal(err)
	}
	var dek [32]byte
	copy(dek[:], []byte("01234567890123456789012345678901"))
	wrapped, err := WrapDEK(kek.Current, dek)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnwrapDEK(kek, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if got != dek {
		t.Fatal("dek mismatch")
	}
}

func TestKEKRotationUnwrap(t *testing.T) {
	oldKEK, _ := EphemeralKEK()
	newKEK, _ := EphemeralKEK()
	var dek [32]byte
	copy(dek[:], []byte("abcdefghijklmnopqrstuvwxyz123456"))
	wrapped, err := WrapDEK(oldKEK.Current, dek)
	if err != nil {
		t.Fatal(err)
	}
	combo := KEK{Current: newKEK.Current, Previous: oldKEK.Current, hasPrev: true}
	got, err := UnwrapDEK(combo, wrapped)
	if err != nil || got != dek {
		t.Fatalf("unwrap with previous kek: %v", err)
	}
	rewrapped, err := WrapDEK(newKEK.Current, dek)
	if err != nil {
		t.Fatal(err)
	}
	got2, err := UnwrapDEK(newKEK, rewrapped)
	if err != nil || got2 != dek {
		t.Fatal("rewrap")
	}
}

func TestOrgACannotDecryptOrgB(t *testing.T) {
	var a, b [32]byte
	copy(a[:], []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	copy(b[:], []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
	idA, idB := uuid.New(), uuid.New()
	ringA := auth.RawKeyRing(a, KeyIDUint32(idA))
	ringB := auth.RawKeyRing(b, KeyIDUint32(idB))
	plain := []byte("super-secret")
	enc, err := ringA.WithSealPrefixed(true).Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ringB.Open(enc); err == nil {
		t.Fatal("org B must not decrypt org A blob")
	}
	got, err := ringA.Open(enc)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("org A round trip: %v", err)
	}
}

func TestParseKEKBase64(t *testing.T) {
	var key [32]byte
	for i := range key {
		key[i] = byte(i)
	}
	t.Setenv("FLUTICS_CELL_MASTER_KEY", base64.StdEncoding.EncodeToString(key[:]))
	kek, err := LoadKEK()
	if err != nil {
		t.Fatal(err)
	}
	if kek.Current != key {
		t.Fatal("parse")
	}
}

func TestMissingKEKEnv(t *testing.T) {
	t.Setenv("FLUTICS_CELL_MASTER_KEY", "")
	_, err := LoadKEK()
	if err == nil {
		t.Fatal("expected error")
	}
}
