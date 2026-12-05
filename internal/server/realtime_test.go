package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/cluster"
)

func TestRealtimeRoute(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	// Publishing realtime apps is refused until the SDK exists, so patch the stored manifest.
	var appID, orgID string
	must(t, e.svc.DB.QueryRow(ctx, `update flutics.app_versions v set manifest = jsonb_set(v.manifest, '{realtime}', '[{"name":"news"}]')
		from flutics.apps a where a.current_version_id = v.id and a.slug = 'fixture-crm' returning a.id, a.org_id`).Scan(&appID, &orgID))
	go cluster.New(e.svc.DB, "", "test", nil).Listen(ctx, e.svc.DB, map[string]func(string){cluster.ChanRealtime: e.svc.WakeRealtime})

	token := func(userID, app string) *client {
		tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(userID, app, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
		must(t, err)
		c := e.anon()
		c.bearer, c.origin = tok, ""
		return c
	}
	path := scopedAppAPI("ws-a", "fixture-crm", "/realtime")
	body := `{"subscribe":[{"channel":"news"}]}`
	post := func(c *client) *http.Response {
		return c.req("POST", path, strings.NewReader(body), "application/json")
	}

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
	for name, c := range map[string]*client{
		"session cookie":  e.login("member"),
		"pat":             patClient,
		"service token":   svcClient,
		"other app":       token(e.users["member"].ID, "00000000-0000-0000-0000-000000000001"),
		"anonymous token": token("", appID),
		"no access":       token(e.users["outsider"].ID, appID),
		"external":        token(ext.ID, appID),
		"no credentials":  e.anon(),
	} {
		resp := post(c)
		resp.Body.Close()
		if resp.StatusCode != 401 && resp.StatusCode != 403 && resp.StatusCode != 404 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}

	// A token about to expire, so the end of the stream can be seen.
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.AppClaims{Workspace: e.wsA.ID, Epoch: e.svc.SharesEpoch(ctx, e.wsA.ID),
		RegisteredClaims: jwt.RegisteredClaims{Subject: e.users["viewer"].ID, Audience: jwt.ClaimStrings{"app:" + appID},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(4 * time.Second)), Issuer: "flutics"}}).SignedString([]byte(e.svc.Cfg.Secret))
	must(t, err)
	c := e.anon()
	c.bearer, c.origin = tok, ""
	resp := post(c)
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("subscribe: %d %q %s", resp.StatusCode, ct, b)
	}
	in := bufio.NewScanner(resp.Body)
	next := func() (name string, data map[string]any) {
		t.Helper()
		for in.Scan() {
			switch line := in.Text(); {
			case strings.HasPrefix(line, "event: "):
				name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				must(t, json.Unmarshal([]byte(line[len("data: "):]), &data))
			case line == "":
				return name, data
			}
		}
		return "", nil
	}
	if name, data := next(); name != "gap" || data["channel"] != "news" {
		t.Fatalf("first event: %s %v", name, data)
	}
	if name, data := next(); name != "ready" || len(data["subscriptions"].([]any)) != 1 {
		t.Fatalf("second event: %s %v", name, data)
	}
	// The listener wakes the stream: the row and its notification commit together.
	time.Sleep(300 * time.Millisecond) // LISTEN may still be starting
	_, err = e.svc.DB.Exec(ctx, `with m as (insert into flutics.realtime_messages(org_id, app_id, channel, data, created_at)
		values ($1, $2, 'news', '{"n":9007199254740993}', clock_timestamp()) returning app_id)
		select pg_notify('flutics_realtime', app_id::text || ':news:') from m`, orgID, appID)
	must(t, err)
	if !in.Scan() || in.Text() != "event: message" || !in.Scan() || !strings.Contains(in.Text(), `"data":{"n":9007199254740993}`) {
		t.Fatalf("message: %q %v", in.Text(), in.Err())
	}
	in.Scan()
	if name, _ := next(); name != "" || in.Err() != nil {
		t.Fatalf("stream did not end with the token: %q %v", name, in.Err())
	}
}
