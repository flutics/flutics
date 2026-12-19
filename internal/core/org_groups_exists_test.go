package core

import "testing"

// A group named "finance-team" must not shadow the slug of a declared "Finance Team".
func TestOrgGroupDeclaredExistsKeepsNameAndSlugApart(t *testing.T) {
	have := map[string]bool{}
	markOrgGroupExists("finance-team", "ext-900", have)
	if orgGroupDeclaredExists("Finance Team", "finance-team", have) {
		t.Fatal("name key matched a different group's slug lookup")
	}
	if !orgGroupDeclaredExists("FINANCE-TEAM", "x", have) || !orgGroupDeclaredExists("Other", "EXT-900", have) {
		t.Fatal("case-insensitive name/slug match missing")
	}
}
