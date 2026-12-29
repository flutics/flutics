package core

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

const shareScopeApp = `
manifest: 1
name: Shared scope
slug: share-scope
agent: all
tables:
  items:
    columns:
      label: { type: text, required: true, max_length: 80 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "current_user_kind() = 'internal' or (current_user_kind() = 'shared' and owner_id = current_user_id())"
      insert: "current_user_kind() = 'internal' or (current_user_kind() = 'shared' and owner_id = current_user_id())"
queries:
  - id: list_items
    sql: select id, label from items order by created_at
    rate_limit: 1000/min
actions:
  - id: add_item
    kind: insert_data
    table: items
    args: { label: {} }
    allow_shared: true
    rate_limit: 1000/min
  - id: add_secret
    kind: insert_data
    table: items
    args: { label: {} }
    rate_limit: 1000/min
`

func TestSharedUserAllowSharedAction(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	adminPerms, _ := rbac.Effective(ctx, f.s.DB, f.owner.ID, f.wsA.ID)
	res, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(shareScopeApp),
		Bundle:  []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: adminPerms, Trigger: "test",
	})
	must(t, err)
	appID := res.App.ID
	guest := f.guest(t, "guest1@t.test")
	_, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &appID, "user", &guest.ID)
	must(t, err)
	shared, err := f.s.LoadIdentityForUser(ctx, guest, f.wsA.ID)
	must(t, err)
	if shared.Kind != "shared" {
		t.Fatalf("identity kind %q", shared.Kind)
	}
	_, err = f.s.RunAction(ctx, appID, "add_item", map[string]any{"label": "ok"}, shared, nil)
	must(t, err)
	if _, err := f.s.RunAction(ctx, appID, "add_secret", map[string]any{"label": "no"}, shared, nil); status(err) != 403 {
		t.Fatalf("non-opted action: %v", err)
	}
	var details string
	must(t, f.s.DB.QueryRow(ctx, `select details::text from flutics.audit_events where action = 'action.mutation' order by id desc limit 1`).Scan(&details))
	if !strings.Contains(details, "identity_kind") || !strings.Contains(details, "share_id") {
		t.Fatalf("audit details: %s", details)
	}
}

func TestTeamShareGrantsAndRevokes(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	adminPerms, _ := rbac.Effective(ctx, f.s.DB, f.owner.ID, f.wsA.ID)
	res, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(shareScopeApp),
		Bundle: []byte("export default function App(){return null}"), ActorID: f.owner.ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	appID := res.App.ID
	team, err := f.s.CreateOrgGroup(ctx, "Controllers", "")
	must(t, err)
	must(t, f.s.SetOrgGroupMembers(ctx, team.ID, []string{f.alice.ID}))
	sh, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &appID, "team", &team.ID)
	must(t, err)
	if !f.s.UserHasShareOnApp(ctx, f.alice.ID, appID) {
		t.Fatal("team share not visible")
	}
	must(t, f.s.SetOrgGroupMembers(ctx, team.ID, []string{}))
	if f.s.UserHasShareOnApp(ctx, f.alice.ID, appID) {
		t.Fatal("member removal should drop share access immediately")
	}
	must(t, f.s.SetOrgGroupMembers(ctx, team.ID, []string{f.alice.ID}))
	if !f.s.UserHasShareOnApp(ctx, f.alice.ID, appID) {
		t.Fatal("member re-add should restore access")
	}
	_, err = f.s.RevokeShare(ctx, f.wsA.ID, ShareTarget{ShareID: sh.ID, AppID: appID})
	must(t, err)
	if f.s.UserHasShareOnApp(ctx, f.alice.ID, appID) {
		t.Fatal("share revocation should apply immediately")
	}
}

func TestSharedRLSScopesQueryRows(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	adminPerms, _ := rbac.Effective(ctx, f.s.DB, f.owner.ID, f.wsA.ID)
	res, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(shareScopeApp),
		Bundle: []byte("export default function App(){return null}"), ActorID: f.owner.ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	appID := res.App.ID
	ga, gb := f.guest(t, "guest-a@t.test"), f.guest(t, "guest-b@t.test")
	for _, u := range []*User{ga, gb} {
		_, err = f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &appID, "user", &u.ID)
		must(t, err)
	}
	alice, err := f.s.LoadIdentityForUser(ctx, ga, f.wsA.ID)
	must(t, err)
	bob, err := f.s.LoadIdentityForUser(ctx, gb, f.wsA.ID)
	must(t, err)
	_, err = f.s.RunAction(ctx, appID, "add_item", map[string]any{"label": "alice-row"}, alice, nil)
	must(t, err)
	_, err = f.s.RunAction(ctx, appID, "add_item", map[string]any{"label": "bob-row"}, bob, nil)
	must(t, err)
	q, err := f.s.RunQuery(ctx, appID, "list_items", nil, alice)
	must(t, err)
	if q.RowCount != 1 || q.Rows[0]["label"] != "alice-row" {
		t.Fatalf("shared caller saw rows outside scope: %+v", q.Rows)
	}
}

func TestTeamShareRefusesOtherOrg(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSharingEnabled(ctx, f.wsA.ID, true))
	adminPerms, _ := rbac.Effective(ctx, f.s.DB, f.owner.ID, f.wsA.ID)
	res, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(shareScopeApp),
		Bundle: []byte("export default function App(){return null}"), ActorID: f.owner.ID, Perms: adminPerms, Trigger: "test"})
	must(t, err)
	appID := res.App.ID
	other, _ := org.ParseID("00000000-0000-0000-0000-000000000055")
	_, err = f.s.DB.Exec(org.WithSystem(ctx), `insert into flutics.orgs (id, slug, name, status) values ($1,'other-team-org','Other','active') on conflict do nothing`, other.String())
	must(t, err)
	foreign, err := f.s.CreateOrgGroup(org.WithContext(ctx, other), "Foreign", "")
	must(t, err)
	if _, err := f.s.CreateShare(ctx, f.wsA.ID, f.owner.ID, nil, &appID, "team", &foreign.ID); status(err) != 404 {
		t.Fatalf("cross-org team share: %v", err)
	}
}

// guest is an org user with no membership in either fixture workspace.
func (f *fixture) guest(t *testing.T, email string) *User {
	t.Helper()
	u, err := f.s.CreateUser(ctx, f.org, email, "guest", "password-123", "local", nil)
	must(t, err)
	return u
}
