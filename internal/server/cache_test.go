package server

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/flutics/flutics/internal/ratelimit"
)

func TestCacheGet(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	connect := func(addr string) {
		r, err := ratelimit.NewRedis("redis://" + addr)
		must(t, err)
		t.Cleanup(func() { r.Close() })
		e.svc.Cache = r.C
	}
	// Publishing cache apps is refused until writes exist, so patch the stored manifest.
	var appID, orgID string
	must(t, e.svc.DB.QueryRow(ctx, `update flutics.app_versions v set manifest = jsonb_set(v.manifest, '{cache}',
		'[{"name":"mine","ttl":"1m"},{"name":"team","ttl":"1m","shared":true}]')
		from flutics.apps a where a.current_version_id = v.id and a.slug = 'fixture-crm' returning a.id, a.org_id`).Scan(&appID, &orgID))

	token := func(userID, app string) *client {
		tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(userID, app, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
		must(t, err)
		c := e.anon()
		c.bearer, c.origin = tok, ""
		return c
	}
	member, viewer := token(e.users["member"].ID, appID), token(e.users["viewer"].ID, appID)
	path := scopedAppAPI("ws-a", "fixture-crm", "/cache/")
	get := func(c *client, ns, key string) (int, any) {
		var out map[string]any
		st := c.do("POST", path+ns+"/get", map[string]string{"key": key}, &out)
		return st, out["value"]
	}

	if st, v := get(member, "mine", "k"); st != 200 || v != nil {
		t.Fatalf("without redis: %d %v", st, v)
	}
	connect(mr.Addr())
	prefix := "flutics:" + e.svc.Cfg.Cell.CellID + ":" + orgID + ":" + appID + ":c:"
	mr.Set(prefix+"mine:u:"+e.users["member"].ID+":k", `"member's"`)
	mr.Set(prefix+"team:s:k", `{"n":1}`)
	mr.Set(prefix+"mine:u:"+e.users["member"].ID+":bad", `not json`)
	if st, v := get(member, "mine", "k"); st != 200 || v != "member's" {
		t.Fatalf("own entry: %d %v", st, v)
	}
	if st, v := get(viewer, "mine", "k"); st != 200 || v != nil {
		t.Fatalf("another user's entry: %d %v", st, v)
	}
	if st, v := get(viewer, "team", "k"); st != 200 || v.(map[string]any)["n"] != 1.0 {
		t.Fatalf("shared entry: %d %v", st, v)
	}
	if st, v := get(member, "mine", "bad"); st != 200 || v != nil {
		t.Fatalf("corrupt entry: %d %v", st, v)
	}
	if st, _ := get(member, "nope", "k"); st != 404 {
		t.Fatalf("undeclared namespace: %d", st)
	}
	for _, key := range []string{"", "a b", "a/b", "a*", strings.Repeat("a", 201)} {
		if st, _ := get(member, "mine", key); st != 400 {
			t.Fatalf("key %q: %d", key, st)
		}
	}

	// A share-only user may read; creating the share revokes older tokens.
	old := token(e.users["outsider"].ID, appID)
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := e.login("admin").do("POST", scopedAppAPI("ws-a", "fixture-crm", "/shares"),
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share: %d", st)
	}
	if st, _ := get(old, "team", "k"); st != 401 {
		t.Fatalf("revoked token: %d", st)
	}
	if st, v := get(token(e.users["outsider"].ID, appID), "team", "k"); st != 200 || v == nil {
		t.Fatalf("share-only user: %d %v", st, v)
	}
	member, viewer = token(e.users["member"].ID, appID), token(e.users["viewer"].ID, appID)

	svcToken, _, err := e.svc.CreateServiceToken(ctx, e.wsA.ID, e.users["owner"].ID, "svc", []string{"apps:read"})
	must(t, err)
	svcClient := e.anon()
	svcClient.bearer = svcToken
	pat, _, err := e.svc.CreateAPIToken(ctx, e.users["member"].ID, e.wsA.ID, "pat", []string{"apps:read"}, 0)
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
		"no access":       token(noAccess.ID, appID),
		"external":        token(ext.ID, appID),
		"suspended":       suspended,
		"no credentials":  e.anon(),
	} {
		if st, v := get(c, "team", "k"); (st != 401 && st != 403 && st != 404) || v != nil {
			t.Errorf("%s: %d %v", name, st, v)
		}
	}
	if st := member.do("POST", scopedAppAPI("ws-b", "fixture-crm", "/cache/team/get"), map[string]string{"key": "k"}, nil); st != 404 {
		t.Errorf("other workspace: %d", st)
	}

	hung, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer hung.Close()
	connect(hung.Addr().String())
	start := time.Now()
	if st, v := get(member, "team", "k"); st != 200 || v != nil {
		t.Fatalf("outage: %d %v", st, v)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("outage get took %s", d)
	}
}
