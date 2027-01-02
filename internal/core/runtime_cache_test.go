package core

import (
	"testing"
	"time"
)

func rtCacheSize(s *Service) int {
	n := 0
	s.rtCache.Range(func(_, _ any) bool { n++; return true })
	return n
}

func TestRuntimeCacheEvictsStaleVersions(t *testing.T) {
	f := setup(t)
	const yaml = `manifest: 1
name: Cache Test
slug: cache-test
tables:
  items:
    columns:
      title: { type: text }
    rls: { select: "true" }
`
	res1, err := f.publish(t, f.wsA, f.owner, yaml)
	must(t, err)
	appID := res1.App.ID
	v1 := res1.App.VersionID

	rt1, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	if rt1.VersionID != v1 {
		t.Fatalf("version %q", rt1.VersionID)
	}
	stale := rt1
	stale.loadedAt = time.Now().Add(-31 * time.Second)

	rt2, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	if rt2 == stale {
		t.Fatal("stale runtime entry was not replaced")
	}
	if time.Since(rt2.loadedAt) > 5*time.Second {
		t.Fatalf("fresh loadedAt: %v", rt2.loadedAt)
	}

	res2, err := f.publish(t, f.wsA, f.owner, `manifest: 1
name: Cache Test Two
slug: cache-test
tables:
  items:
    columns:
      title: { type: text }
    rls: { select: "true" }
`)
	must(t, err)
	v2 := res2.App.VersionID
	if v2 == v1 {
		t.Fatal("expected new version id")
	}

	rt3, err := f.s.runtimeFor(ctx, appID)
	must(t, err)
	if rt3.VersionID != v2 {
		t.Fatalf("current version %q", rt3.VersionID)
	}
	if rtCacheSize(f.s) < 2 {
		t.Fatalf("expected both versions cached, got %d", rtCacheSize(f.s))
	}
	if c, ok := f.s.rtCache.Load(v1); ok {
		c.(*appRuntime).loadedAt = time.Now().Add(-rtCacheTTL - time.Second)
	} else {
		t.Fatal("missing v1 cache entry")
	}
	if c, ok := f.s.rtCache.Load(v2); ok {
		c.(*appRuntime).loadedAt = time.Now().Add(-31 * time.Second)
	} else {
		t.Fatal("missing v2 cache entry")
	}

	_, err = f.s.runtimeFor(ctx, appID)
	must(t, err)
	if _, ok := f.s.rtCache.Load(v1); ok {
		t.Fatal("expired version still in rtCache")
	}
	if rtCacheSize(f.s) != 1 {
		t.Fatalf("rtCache len %d", rtCacheSize(f.s))
	}
}
