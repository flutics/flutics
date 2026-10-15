package core

import (
	"testing"
)

func TestPutPrefsRejectsNonMemberWorkspace(t *testing.T) {
	f := setup(t)
	unknown := "no-such-ws"
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", &unknown); err == nil || err.Error() != "unknown workspace" {
		t.Fatalf("unknown slug: got %v", err)
	}
	if err := f.s.PutPrefs(ctx, f.alice.ID, "system", &f.wsB.Slug); err == nil || err.Error() != "unknown workspace" {
		t.Fatalf("non-member slug must match unknown: got %v", err)
	}
}
