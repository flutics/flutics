package bootstrap_test

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/bootstrap"
	"github.com/flutics/flutics/internal/core"
	orgpkg "github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

const instanceAdminBackfillKey = "instance_admin_backfill_v1"

func TestFreshEmptyDBBootstrapInstanceAdmin(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "inst_admin_fresh")
	s := core.New(pool, st, cfg)
	ctx := context.Background()
	if err := rbac.EnsureBuiltins(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureInstanceAdmins(ctx); err != nil {
		t.Fatal(err)
	}
	var backfillDone bool
	if err := pool.QueryRow(ctx, `select exists(select 1 from flutics.instance_settings where key = $1)`, instanceAdminBackfillKey).Scan(&backfillDone); err != nil {
		t.Fatal(err)
	}
	if backfillDone {
		t.Fatal("backfill must not complete before bootstrap creates an instance admin")
	}
	email := "boot@t.test"
	if err := bootstrap.Run(ctx, s, bootstrap.Options{
		Email: email, Password: "password-123", OrgName: "Org", WsSlug: "main",
	}); err != nil {
		t.Fatal(err)
	}
	var uid string
	var oidStr string
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, `select set_config('flutics.org_id', (select id::text from flutics.orgs where slug = 'default'), true)`).Scan(&oidStr); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `select id::text from flutics.users where lower(email) = lower($1)`, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	oid, err := orgpkg.ParseID(oidStr)
	if err != nil {
		t.Fatal(err)
	}
	ctx = orgpkg.WithContext(ctx, oid)
	if !s.IsInstanceAdmin(ctx, uid) {
		t.Fatal("bootstrap user should be instance admin")
	}
	if err := s.EnsureInstanceAdmins(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.IsInstanceAdmin(ctx, uid) {
		t.Fatal("bootstrap user should stay instance admin after EnsureInstanceAdmins")
	}
	if err := s.EnsureInstanceAdmins(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.IsInstanceAdmin(ctx, uid) {
		t.Fatal("bootstrap user should stay instance admin after simulated restart")
	}
}

func TestEnsureInstanceAdminsEnvEmailOnBoot(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "inst_admin_env")
	cfg.InstanceAdminEmails = []string{"env-admin@t.test"}
	s := core.New(pool, st, cfg)
	ctx := context.Background()
	org, err := s.DefaultOrgID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := s.CreateUser(ctx, org, "env-admin@t.test", "env", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureInstanceAdmins(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.IsInstanceAdmin(ctx, extra.ID) {
		t.Fatal("FLUTICS_INSTANCE_ADMINS email should grant instance admin")
	}
	if err := s.EnsureInstanceAdmins(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.IsInstanceAdmin(ctx, extra.ID) {
		t.Fatal("env-granted admin should persist after restart")
	}
}
