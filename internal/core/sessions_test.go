package core

import (
	"context"
	"testing"
)

func TestPutPrefsRejectsNonMemberWorkspace(t *testing.T) {
	f := setup(t)
	unknown := "no-such-ws"
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", &unknown, nil); err == nil || err.Error() != "unknown workspace" {
		t.Fatalf("unknown slug: got %v", err)
	}
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", &f.wsB.Slug, nil); err == nil || err.Error() != "unknown workspace" {
		t.Fatalf("non-member slug must match unknown: got %v", err)
	}
}

func TestPutPrefsLocale(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pt := "pt-BR"
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", nil, &pt); err != nil {
		t.Fatal(err)
	}
	if got := f.s.GetPrefs(ctx, f.alice.ID).Locale; got != "pt-BR" {
		t.Fatalf("locale = %q, want pt-BR", got)
	}
	theme := "dark"
	if err := f.s.PutPrefs(ctx, f.alice.ID, theme, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.s.GetPrefs(ctx, f.alice.ID).Locale; got != "pt-BR" {
		t.Fatalf("omitting locale must preserve it, got %q", got)
	}
	bad := "fr"
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", nil, &bad); err == nil {
		t.Fatal("unsupported locale must be rejected")
	}
}
