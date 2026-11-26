package config

import "testing"

func TestParseGrantsV2(t *testing.T) {
	cases := map[string]string{
		"":           GrantsV2Off,
		"off":        GrantsV2Off,
		"DUAL-WRITE": GrantsV2DualWrite,
		" read ":     GrantsV2Read,
		"write":      GrantsV2Write,
		"bogus":      GrantsV2Off,
	}
	for in, want := range cases {
		if got := ParseGrantsV2(in); got != want {
			t.Fatalf("ParseGrantsV2(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDualWriteAccessGrants(t *testing.T) {
	off := Config{GrantsV2: GrantsV2Off}
	if off.DualWriteAccessGrants() {
		t.Fatal("off should not dual-write")
	}
	dual := Config{GrantsV2: GrantsV2DualWrite}
	if !dual.DualWriteAccessGrants() {
		t.Fatal("dual-write should mirror grants")
	}
	write := Config{GrantsV2: GrantsV2Write}
	if !write.DualWriteAccessGrants() {
		t.Fatal("write should mirror grants")
	}
}
