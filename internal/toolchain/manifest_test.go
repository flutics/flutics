package toolchain

import "testing"

func TestToolchainCacheControl(t *testing.T) {
	const id = "abc123deadbeef"
	if CacheControl("sdk.js", id, id) != "public, max-age=31536000, immutable" {
		t.Fatal("versioned entry should be immutable")
	}
	if CacheControl("sdk.js", "", id) != "no-cache" {
		t.Fatal("unversioned entry should not be cached")
	}
	if CacheControl("sdk.js", "wrong", id) != "no-cache" {
		t.Fatal("wrong v should not be cached")
	}
	if CacheControl("c-ABC123.js", "", "") != "public, max-age=31536000, immutable" {
		t.Fatal("hashed chunk should be immutable")
	}
}

func TestItemURL(t *testing.T) {
	if ItemURL("2026.10", "sdk.js", "dead") != "/tc/2026.10/sdk.js?v=dead" {
		t.Fatal(ItemURL("2026.10", "sdk.js", "dead"))
	}
	if ItemURL("2026.10", "sdk.js", "") != "/tc/2026.10/sdk.js" {
		t.Fatal("empty build id")
	}
}
