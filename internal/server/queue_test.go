package server

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func TestQueueSend(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	yaml, err := os.ReadFile("testdata/fixture-crm/flutics.yaml")
	must(t, err)
	queued := strings.Replace(string(yaml), "  - id: create_deal\n", "  - id: create_deal\n    queue: true\n", 1)
	perms, err := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	must(t, err)
	res, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(queued), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
	appID := res.App.ID

	token := func(userID, app string) *client {
		tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(userID, app, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
		must(t, err)
		c := e.anon()
		c.bearer, c.origin = tok, ""
		return c
	}
	path := scopedAppAPI("ws-a", "fixture-crm", "/queue/create_deal")
	body := map[string]any{"args": map[string]any{"company_id": "00000000-0000-0000-0000-000000000002", "title": "t"}}
	events := func() (n int) {
		must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.app_events where type like 'queue:%'`).Scan(&n))
		return n
	}

	if st := token(e.users["member"].ID, appID).do("POST", path, body, nil); st != 200 || events() != 1 {
		t.Fatalf("member: %d, events %d", st, events())
	}
	var actor string
	must(t, e.svc.DB.QueryRow(ctx, `select actor_id::text from flutics.app_events where type like 'queue:%'`).Scan(&actor))
	if actor != e.users["member"].ID {
		t.Fatalf("actor %s", actor)
	}
	if st := token(e.users["member"].ID, appID).do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queue/update_deal"), body, nil); st != 404 {
		t.Fatalf("action that is not queued: %d", st)
	}

	// A share-only (Viewer) user may not send: queueing is an action; creating the share revokes older tokens.
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := e.login("admin").do("POST", scopedAppAPI("ws-a", "fixture-crm", "/shares"),
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share: %d", st)
	}
	if st := token(e.users["outsider"].ID, appID).do("POST", path, body, nil); st != 403 || events() != 1 {
		t.Fatalf("share-only user: %d, events %d", st, events())
	}

	svcToken, _, err := e.svc.CreateServiceToken(ctx, e.wsA.ID, e.users["owner"].ID, "svc", []string{"apps:read", "apps:execute"})
	must(t, err)
	svcClient := e.anon()
	svcClient.bearer = svcToken
	pat, _, err := e.svc.CreateAPIToken(ctx, e.users["member"].ID, e.wsA.ID, "pat", []string{"apps:read", "apps:execute"}, 0)
	must(t, err)
	patClient := e.anon()
	patClient.bearer = pat
	ext, err := e.svc.CreateUser(ctx, e.org, "ext@x.test", "ext", pw, "local", nil)
	must(t, err)
	_, err = e.svc.DB.Exec(ctx, `update flutics.users set kind = 'external' where id = $1`, ext.ID)
	must(t, err)
	noAccess, err := e.svc.CreateUser(ctx, e.org, "none@t.test", "none", pw, "local", nil)
	must(t, err)
	suspended := token(e.users["builder"].ID, appID)
	// Status changed directly, so the token stays unrevoked and the route's own check runs.
	_, err = e.svc.DB.Exec(ctx, `update flutics.users set status = 'suspended' where id = $1`, e.users["builder"].ID)
	must(t, err)
	for name, c := range map[string]*client{
		"session cookie":  e.login("member"),
		"pat":             patClient,
		"service token":   svcClient,
		"other app":       token(e.users["member"].ID, "00000000-0000-0000-0000-000000000001"),
		"anonymous token": token("", appID),
		"viewer":          token(e.users["viewer"].ID, appID),
		"no access":       token(noAccess.ID, appID),
		"external":        token(ext.ID, appID),
		"suspended":       suspended,
		"no credentials":  e.anon(),
	} {
		if st := c.do("POST", path, body, nil); st != 401 && st != 403 && st != 404 {
			t.Errorf("%s: %d", name, st)
		}
	}
	if st := token(e.users["member"].ID, appID).do("POST", scopedAppAPI("ws-b", "fixture-crm", "/queue/create_deal"), body, nil); st != 404 {
		t.Errorf("other workspace: %d", st)
	}
	if n := events(); n != 1 {
		t.Fatalf("a rejected send stored an event: %d", n)
	}
}
