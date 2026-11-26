package core

import (
	"bytes"
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCellPublishOrgRLS(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "cell_publish_rls")
	sys := org.WithSystem(context.Background())
	acme, err := org.ParseID("00000000-0000-0000-0000-0000000000ac")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := org.ParseID("00000000-0000-0000-0000-0000000000be")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active'),($2,'beta','Beta','active') on conflict do nothing`, acme.String(), beta.String()); err != nil {
		t.Fatal(err)
	}
	if err := rbac.EnsureBuiltins(org.WithContext(sys, acme), pool); err != nil {
		t.Fatal(err)
	}
	acmeCtx := org.WithContext(sys, acme)
	if _, err := pool.Exec(acmeCtx, `insert into flutics.workspaces (org_id, slug, name) values ($1,'default','Default') on conflict (org_id, slug) do nothing`, acme.String()); err != nil {
		t.Fatal(err)
	}
	var wsID string
	if err := pool.QueryRow(acmeCtx, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`, acme.String()).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	ownerID := uuid.NewString()
	hash := "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	if _, err := pool.Exec(acmeCtx, `insert into flutics.users (id, org_id, email, name, password_hash, source, status)
		values ($1,$2,'owner@example.test','Owner',$3,'local','active')`, ownerID, acme.String(), hash); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(acmeCtx, `insert into flutics.workspace_members (workspace_id, user_id, org_id, source) values ($1,$2,$3,'local') on conflict do nothing`, wsID, ownerID, acme.String()); err != nil {
		t.Fatal(err)
	}
	var roleOwner string
	if err := pool.QueryRow(acmeCtx, `select id::text from flutics.roles where org_id = $1 and builtin and name = 'Owner' limit 1`, acme.String()).Scan(&roleOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(acmeCtx, `insert into flutics.role_bindings (workspace_id, org_id, role_id, subject_type, subject_id)
		values ($1,$2,$3,'user',$4) on conflict do nothing`, wsID, acme.String(), roleOwner, ownerID); err != nil {
		t.Fatal(err)
	}

	cfg.Cell.Mode = true
	st, err := storage.OpenWith(storage.Config{Kind: storage.KindPostgres, CellMode: true}, pool)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(pool, st, cfg)
	svc.Limiter.Disabled = true

	perms, err := rbac.Effective(acmeCtx, pool, ownerID, wsID)
	if err != nil {
		t.Fatal(err)
	}
	manifestYAML := []byte(`manifest: 1
name: Demo
slug: demo-rls
version: 1.0.0
toolchain: "2026.10"
tables:
  items:
    columns:
      name: { type: text }
`)
	bundle := []byte("export default function App(){return null}")

	publish := func(version string) *PublishResult {
		t.Helper()
		y := bytes.ReplaceAll(manifestYAML, []byte("1.0.0"), []byte(version))
		ctx := WithRequestOrg(acmeCtx, &RequestOrg{Org: org.Org{ID: acme, Slug: "acme", Status: org.StatusActive}})
		res, err := svc.Publish(ctx, PublishInput{
			WorkspaceID: wsID, ManifestYAML: y, Bundle: bundle,
			ActorID: ownerID, Perms: perms, Trigger: "test",
		})
		if err != nil {
			t.Fatalf("publish %s: %v", version, err)
		}
		return res
	}

	res := publish("1.0.0")
	assertPublishOrgRows(t, pool, acmeCtx, acme, res.App.ID)

	betaCtx := org.WithContext(context.Background(), beta)
	var cross int
	if err := pool.QueryRow(betaCtx, `select count(*) from flutics.apps where slug = 'demo-rls'`).Scan(&cross); err != nil {
		t.Fatal(err)
	}
	if cross != 0 {
		t.Fatalf("beta org read acme app rows: %d", cross)
	}

	publish("1.0.1")
}

func assertPublishOrgRows(t *testing.T, pool *pgxpool.Pool, ctx context.Context, acme org.ID, appID string) {
	t.Helper()
	want := acme.String()
	var appOrg, verOrg, blobOrg string
	if err := pool.QueryRow(ctx, `select org_id::text from flutics.apps where id = $1`, appID).Scan(&appOrg); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select org_id::text from flutics.app_versions where app_id = $1 order by published_at desc limit 1`, appID).Scan(&verOrg); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select org_id::text from flutics.blobs where key like $1 limit 1`, appID+"%").Scan(&blobOrg); err != nil {
		t.Fatal(err)
	}
	for _, got := range []string{appOrg, verOrg, blobOrg} {
		if got != want {
			t.Fatalf("want org %s, got %s", want, got)
		}
	}
	var audCount int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.app_audience where app_id = $1 and org_id = $2`, appID, want).Scan(&audCount); err != nil {
		t.Fatal(err)
	}
	if audCount != 1 {
		t.Fatalf("app_audience org rows: %d", audCount)
	}
}
