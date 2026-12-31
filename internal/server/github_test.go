package server

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/cpintegrations"
	"github.com/flutics/flutics/internal/deploys"
	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

type fakeGitHub struct {
	mu       sync.Mutex
	url      string // archive link handed out by source
	err      error  // returned by source
	sources  int
	statuses []string
}

func (f *fakeGitHub) Do(_ context.Context, _ cpintegrations.Caller, _, _, _, route string, in, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch route {
	case "source":
		f.sources++
		if f.err != nil {
			return f.err
		}
		return json.Unmarshal([]byte(`{"sha":"abc123","url":"`+f.url+`"}`), out)
	case "status":
		f.statuses = append(f.statuses, in.(map[string]string)["state"])
	}
	return nil
}

type deployEnv struct {
	*env
	orgID org.ID
	d     *deploys.Service
	gh    *fakeGitHub
	files map[string]string // the repository content
	ctx   context.Context
	n     int
}

const pushedManifest = `manifest: 1
name: Pushed
slug: pushed
toolchain: "2026.10"
tables:
  notes:
    columns:
      title: { type: text }
      body:  { type: text }
    rls:
      select: "true"
`

func newDeployEnv(t *testing.T) *deployEnv {
	t.Helper()
	e := setup(t)
	x := &deployEnv{env: e, gh: &fakeGitHub{}, orgID: org.ID(uuid.MustParse(e.org))}
	x.ctx = org.WithContext(context.Background(), x.orgID)
	x.files = map[string]string{"flutics.yaml": pushedManifest, "src/main.tsx": "export default function App(){return null}"}
	archive := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		for name, body := range x.files {
			_ = tw.WriteHeader(&tar.Header{Name: "acme-site-abc123/" + name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
			_, _ = tw.Write([]byte(body))
		}
		_ = tw.Close()
		_ = gz.Close()
	}))
	t.Cleanup(archive.Close)
	x.gh.url = archive.URL + "/tarball"
	e.svc.Cfg.Cell.BaseDomain = "cells.test"
	x.d = &deploys.Service{Core: e.svc, Broker: x.gh, HTTP: archive.Client()}
	return x
}

func (x *deployEnv) link(user string) deploys.Link {
	x.t.Helper()
	l, err := x.d.Create(x.ctx, x.orgID, x.wsA.ID, x.users[user].ID, deploys.Link{AccountID: "42", Repo: "site", Branch: "main", AppSlug: "pushed"})
	must(x.t, err)
	return l
}

func (x *deployEnv) push(id org.ID, delivery, account, repo, ref string) {
	x.t.Helper()
	ev, _ := json.Marshal(map[string]any{"type": "push", "ref": ref, "after": "abc123", "repository": map[string]any{"name": repo}})
	must(x.t, x.d.Handle(org.WithContext(context.Background(), id), id, cell.IntegrationDelivery{Provider: "github", AccountID: account, DeliveryID: delivery, Event: ev}))
}

func (x *deployEnv) rows() int {
	x.t.Helper()
	var n int
	must(x.t, x.svc.DB.QueryRow(x.ctx, `select count(*) from flutics.deploys where link_id is not null`).Scan(&n))
	return n
}

// deploy pushes once, runs the worker and returns the link as listed.
func (x *deployEnv) deploy() deploys.Link {
	x.t.Helper()
	x.n++
	x.push(x.orgID, uuid.NewString(), "42", "site", "refs/heads/main")
	must(x.t, x.d.RunOnce(context.Background()))
	links, err := x.d.List(x.ctx, x.wsA.ID)
	must(x.t, err)
	return links[0]
}

func (x *deployEnv) liveVersions() int {
	x.t.Helper()
	var n int
	must(x.t, x.svc.DB.QueryRow(x.ctx, `select count(*) from flutics.app_versions v join flutics.apps a on a.id = v.app_id where a.slug = 'pushed'`).Scan(&n))
	return n
}

func TestPushPublishesLinkedApp(t *testing.T) {
	x := newDeployEnv(t)
	x.link("owner")

	// Another org with the same repository, account and branch names gets nothing.
	other := org.ID(uuid.New())
	_, err := x.svc.DB.Exec(org.WithSystem(context.Background()), `insert into flutics.orgs(id, slug, name, status) values ($1,'other-org','Other','active')`, other.String())
	must(t, err)
	x.push(other, "d0", "42", "site", "refs/heads/main")
	x.push(x.orgID, "d0", "43", "site", "refs/heads/main")
	x.push(x.orgID, "d0", "42", "elsewhere", "refs/heads/main")
	x.push(x.orgID, "d0", "42", "site", "refs/heads/dev")
	x.push(x.orgID, "d0", "42", "site", "refs/tags/main")
	if n := x.rows(); n != 0 {
		t.Fatalf("unmatched pushes queued %d rows", n)
	}
	x.push(x.orgID, "d1", "42", "Site", "refs/heads/main")
	x.push(x.orgID, "d1", "42", "Site", "refs/heads/main") // redelivery
	x.push(x.orgID, "d2", "42", "site", "refs/heads/main")
	if n := x.rows(); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	must(t, x.d.RunOnce(context.Background()))
	links, err := x.d.List(x.ctx, x.wsA.ID)
	must(t, err)
	if l := links[0]; l.Status != "success" || l.SHA != "abc123" {
		t.Fatalf("link = %+v", l)
	}
	if x.gh.sources != 1 || x.liveVersions() != 1 || strings.Join(x.gh.statuses, ",") != "pending,success" {
		t.Fatalf("sources=%d versions=%d statuses=%v", x.gh.sources, x.liveVersions(), x.gh.statuses)
	}

	x.push(x.orgID, "d1", "42", "site", "refs/heads/main") // redelivery after the deploy
	if n := x.rows(); n != 2 {
		t.Fatalf("redelivery after success: rows = %d, want 2", n)
	}

	// A push must not pick another app.
	x.files["flutics.yaml"] = strings.Replace(pushedManifest, "slug: pushed", "slug: fixture-crm", 1)
	if l := x.deploy(); l.Status != "failed" || !strings.Contains(l.Error, "fixture-crm") {
		t.Fatalf("other slug: %+v", l)
	}

	// Raw SQL run at publish is refused, and the live version stays.
	for _, field := range []string{"migrate", "post_migrate", "hooks"} {
		x.files["flutics.yaml"] = strings.Replace(pushedManifest, "    rls:\n", "    "+field+": [\"select 1\"]\n    rls:\n", 1)
		if l := x.deploy(); l.Status != "failed" || !strings.Contains(l.Error, "tables.notes."+field+": raw SQL at publish") {
			t.Fatalf("%s: %+v", field, l)
		}
	}
	if n := x.liveVersions(); n != 1 {
		t.Fatalf("versions = %d, want 1", n)
	}

	// A destructive migration is refused and the live version stays.
	x.files["flutics.yaml"] = strings.Replace(pushedManifest, "      body:  { type: text }\n", "", 1)
	if l := x.deploy(); l.Status != "failed" || !strings.HasPrefix(l.Error, "publish:") {
		t.Fatalf("destructive: %+v", l)
	}
	if n := x.liveVersions(); n != 1 {
		t.Fatalf("versions = %d, want 1", n)
	}
}

func TestPushRefusedForRevokedCreator(t *testing.T) {
	x := newDeployEnv(t)
	// A workspace admin who is not an organization administrator.
	x.link("admin")
	if l := x.deploy(); l.Status != "failed" || !strings.Contains(l.Error, "may no longer deploy") {
		t.Fatalf("link = %+v", l)
	}
	if x.gh.sources != 0 {
		t.Fatal("source was fetched for a creator without permission")
	}
}

func TestPushRetriesTransientFailure(t *testing.T) {
	x := newDeployEnv(t)
	x.link("owner")
	x.gh.err = &cpintegrations.Error{Status: 502, Code: "provider_unavailable"}
	if l := x.deploy(); l.Status != "queued" {
		t.Fatalf("link = %+v", l)
	}
	must(t, x.d.RunOnce(context.Background())) // not due yet
	if x.gh.sources != 1 {
		t.Fatalf("sources = %d", x.gh.sources)
	}
	_, err := x.svc.DB.Exec(x.ctx, `update flutics.deploys set next_attempt_at = now() where link_id is not null`)
	must(t, err)
	x.gh.err = nil
	must(t, x.d.RunOnce(context.Background()))
	links, err := x.d.List(x.ctx, x.wsA.ID)
	must(t, err)
	if links[0].Status != "success" || links[0].Error != "" {
		t.Fatalf("link = %+v", links[0])
	}
}

func TestRepoLinkAPIAuthorization(t *testing.T) {
	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/integrations/github/connections" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"connections":[{"account_id":"42","name":"acme"}]}`))
	}))
	t.Cleanup(cp.Close)
	e := setup(t)
	path := "/api/v1/workspaces/" + e.wsA.ID + "/repo-links"
	in := map[string]string{"account_id": "42", "repo": "site", "branch": "main", "app_slug": "pushed"}
	if st := e.login("owner").do("POST", path, in, nil); st != 404 {
		t.Fatalf("unconfigured: %d want 404", st)
	}
	// Cells use central sign-in, so create the sessions before turning cell mode on.
	clients := map[string]*client{}
	for _, name := range []string{"owner", "admin", "builder", "member", "outsider"} {
		clients[name] = e.login(name)
	}
	login := func(name string) *client {
		c := clients[name]
		c.host, c.origin = "acme.cells.test", "http://acme.cells.test"
		// The jar files cookies under the Host header, so move them there.
		from, _ := url.Parse(e.srv.URL)
		c.hc.Jar.SetCookies(&url.URL{Scheme: "http", Host: c.host, Path: "/"}, c.hc.Jar.Cookies(from))
		return c
	}
	_, key, _ := ed25519.GenerateKey(nil)
	// In cell mode the org comes from the host name, and "default" is reserved.
	_, err := e.svc.DB.Exec(org.WithSystem(context.Background()), `update flutics.orgs set slug = 'acme' where id = $1`, e.org)
	must(t, err)
	e.svc.Cfg.Cell = config.Cell{Mode: true, ManagedPolicy: config.ManagedPolicyOperator, CellID: "cell-test", BaseDomain: "cells.test",
		CPIssuer: "https://login.flutics.test", CPOrgOrigin: cp.URL, BillingAssertionKey: base64.RawURLEncoding.EncodeToString(key.Seed())}

	// The handler reads the base domain when it is built.
	cellSrv := httptest.NewServer(New(e.svc).Handler())
	t.Cleanup(cellSrv.Close)
	e.srv.URL = cellSrv.URL
	const accountsPath = "/api/v1/org/github"

	for _, who := range []string{"admin", "builder", "member"} {
		c := login(who)
		var denied struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if st := c.do("POST", path, in, &denied); st != 403 || strings.Contains(denied.Error.Message, "origin") {
			t.Fatalf("%s create: %d %q want a permission 403", who, st, denied.Error.Message)
		}
		if st := c.do("GET", accountsPath, nil, nil); st != 403 {
			t.Fatalf("%s accounts: %d want 403", who, st)
		}
		if st := c.do("POST", accountsPath+"/disconnect", map[string]string{"account_id": "42"}, nil); st != 403 {
			t.Fatalf("%s disconnect: %d want 403", who, st)
		}
	}
	owner := login("owner")
	var accounts struct {
		Connections []struct {
			Name string `json:"name"`
		} `json:"connections"`
	}
	if st := owner.do("GET", accountsPath, nil, &accounts); st != 200 || len(accounts.Connections) != 1 {
		t.Fatalf("owner accounts: %d %+v", st, accounts)
	}
	for field, bad := range map[string]string{"account_id": "x", "repo": "acme/site", "branch": "a..b", "app_slug": "", "directory": "../up"} {
		body := map[string]string{"account_id": "42", "repo": "site", "branch": "main", "app_slug": "pushed"}
		body[field] = bad
		var msg map[string]any
		if st := owner.do("POST", path, body, &msg); st != 422 {
			t.Fatalf("bad %s: %d want 422 %v", field, st, msg)
		}
	}
	var l deploys.Link
	if st := owner.do("POST", path, in, &l); st != 201 {
		t.Fatalf("create: %d", st)
	}
	if st := owner.do("POST", path, in, nil); st != 409 {
		t.Fatalf("duplicate: %d want 409", st)
	}
	// Another workspace cannot see or delete it.
	otherPath := "/api/v1/workspaces/" + e.wsB.ID + "/repo-links"
	if st := login("outsider").do("DELETE", otherPath+"/"+l.ID, nil, nil); st != 404 {
		t.Fatalf("foreign delete: %d want 404", st)
	}
	if st := login("member").do("GET", path, nil, nil); st != 403 {
		t.Fatalf("member list: %d want 403", st)
	}
	admin := login("admin")
	if st := admin.do("GET", path, nil, nil); st != 200 {
		t.Fatalf("workspace admin list: %d", st)
	}
	if st := admin.do("DELETE", path+"/"+l.ID, nil, nil); st != 200 {
		t.Fatalf("workspace admin delete: %d", st)
	}
}
