package core

import (
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/configfile"
)

func TestIdPRulesGrantWriteModeNoStaleRevoke(t *testing.T) {
	f := setup(t)
	f.s.Cfg.GrantsV2 = config.GrantsV2Write
	t.Cleanup(func() { f.s.Cfg.GrantsV2 = config.GrantsV2Off })

	dana, err := f.s.CreateUser(ctx, f.org, "dana-w@t.test", "dana", "", "local", nil)
	must(t, err)
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"},
	}); err != nil {
		t.Fatal(err)
	}
	granted, revoked, err := f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"})
	must(t, err)
	if granted != 1 || revoked != 0 {
		t.Fatalf("granted=%d revoked=%d", granted, revoked)
	}
	granted, revoked, err = f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"})
	must(t, err)
	if granted != 0 || revoked != 0 {
		t.Fatalf("reconcile steady state: granted=%d revoked=%d", granted, revoked)
	}
	var ag int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.access_grants where scope_type='workspace' and subject_id=$1`, dana.ID).Scan(&ag))
	if ag < 1 {
		t.Fatalf("access_grants rows = %d", ag)
	}
}
