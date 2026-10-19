package server

import (
	"testing"
)

func TestCapabilityLinkTokenE2E(t *testing.T) {
	e := setup(t)
	publishLinkFixtures(t, e)
	if st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/"+linkfixtureSlug+"/token", map[string]any{"link_token": linkFixtureToken}, nil); st != 200 {
		t.Fatalf("valid link token: want 200, got %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/"+linkfixtureSlug+"/token", map[string]any{"link_token": "not-a-real-link-token"}, nil); st != 403 {
		t.Fatalf("invalid link token: want 403, got %d", st)
	}
}
