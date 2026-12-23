package core

import (
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/rbac"
)

func TestRemoveLastWorkspaceOwnerReturns409(t *testing.T) {
	f := setup(t)
	if err := f.s.RemoveMember(ctx, f.wsA.ID, f.owner.ID); status(err) != 409 {
		t.Fatalf("remove sole owner: got %v want 409", err)
	}
}

func TestDemoteLastWorkspaceOwnerReturns409(t *testing.T) {
	f := setup(t)
	member := f.s.BuiltinRoleID(ctx, "Member")
	if err := f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.owner.ID, []string{member}); status(err) != 409 {
		t.Fatalf("demote sole owner: got %v want 409", err)
	}
}

func TestSuspendLastWorkspaceOwnerReturns409(t *testing.T) {
	f := setup(t)
	if err := f.s.SetUserStatus(ctx, f.owner.ID, "suspended"); status(err) != 409 {
		t.Fatalf("suspend sole owner: got %v want 409", err)
	}
}

func TestTwoOwnersRemoveOneSucceeds(t *testing.T) {
	f := setup(t)
	must(t, f.s.AddMember(ctx, f.wsA.ID, f.alice.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.alice.ID, []string{f.s.BuiltinRoleID(ctx, "Owner")}))
	must(t, f.s.RemoveMember(ctx, f.wsA.ID, f.owner.ID))
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	n, err := f.s.countActiveWorkspaceOwners(ctx, tx, f.wsA.ID)
	must(t, err)
	if n != 1 {
		t.Fatalf("owners after removal = %d want 1", n)
	}
}

func TestTwoOwnersDemoteOneSucceeds(t *testing.T) {
	f := setup(t)
	must(t, f.s.AddMember(ctx, f.wsA.ID, f.alice.ID, "local"))
	owner := f.s.BuiltinRoleID(ctx, "Owner")
	member := f.s.BuiltinRoleID(ctx, "Member")
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.alice.ID, []string{owner}))
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.owner.ID, []string{member}))
	p, err := rbac.Effective(ctx, f.s.DB, f.alice.ID, f.wsA.ID)
	must(t, err)
	if !p.Has(rbac.WorkspacesDelete) {
		t.Fatal("alice should still be an owner")
	}
}

func TestConcurrentRemoveBothOwnersExactlyOneSucceeds(t *testing.T) {
	f := setup(t)
	org, err := f.s.DefaultOrgID(ctx)
	must(t, err)
	u2, err := f.s.CreateUser(ctx, org, "owner2@t.test", "owner2", "password-123", "local", nil)
	must(t, err)
	must(t, f.s.AddMember(ctx, f.wsA.ID, u2.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", u2.ID, []string{f.s.BuiltinRoleID(ctx, "Owner")}))

	start := make(chan struct{})
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for _, uid := range []string{f.owner.ID, u2.ID} {
		uid := uid
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := f.s.RemoveMember(ctx, f.wsA.ID, uid)
			statuses <- status(err)
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)

	got := map[int]int{}
	for st := range statuses {
		got[st]++
	}
	if got[200] != 1 || got[409] != 1 {
		t.Fatalf("concurrent owner removals: %v want one 200 and one 409", got)
	}
}

func TestRemoveMemberRevokesWorkspacePAT(t *testing.T) {
	f := setup(t)
	must(t, f.s.AddMember(ctx, f.wsA.ID, f.alice.ID, "local"))
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.alice.ID, []string{f.s.BuiltinRoleID(ctx, "Member")}))
	raw, _, err := f.s.CreateAPIToken(ctx, f.alice.ID, f.wsA.ID, "ws-pat", []string{"apps:read"}, 0)
	must(t, err)
	must(t, f.s.RemoveMember(ctx, f.wsA.ID, f.alice.ID))
	if _, err := f.s.APITokenByRaw(ctx, raw); err != ErrNotFound {
		t.Fatalf("workspace PAT still valid after removal: %v", err)
	}
	must(t, f.s.AddMember(ctx, f.wsA.ID, f.alice.ID, "local"))
	if _, err := f.s.APITokenByRaw(ctx, raw); err != ErrNotFound {
		t.Fatalf("workspace PAT revived after re-add: %v", err)
	}
}

func TestOrgGrantsCannotDemoteLastWorkspaceOwner(t *testing.T) {
	f := setup(t)
	wsID := f.wsA.ID
	member := f.s.BuiltinRoleID(ctx, "Member")
	err := f.s.ReplaceOrgSubjectGrants(ctx, "workspace", &wsID, "user", f.owner.ID, []string{member})
	if status(err) != 409 {
		t.Fatalf("org grants demote sole owner: got %v want 409", err)
	}
}
