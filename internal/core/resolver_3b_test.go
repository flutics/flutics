package core

import (
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/rbac"
)

func TestFolderScopeGrantInResolver(t *testing.T) {
	f := setup(t)
	f.s.Cfg.GrantsV2 = config.GrantsV2Read
	rbac.SetGrantsV2Mode(config.GrantsV2Read)
	t.Cleanup(func() {
		rbac.SetGrantsV2Mode("")
		rbac.InvalidateEffectiveCache()
	})

	u, err := f.s.CreateUser(ctx, f.org, "folder-u@t.test", "fu", "password-123", "local", nil)
	must(t, err)
	must(t, f.s.AddMember(ctx, f.wsA.ID, u.ID, "local"))
	builder := f.s.BuiltinRoleID(ctx, "Builder")
	var parentID, childID string
	must(t, f.s.DB.QueryRow(ctx, `insert into flutics.folders(workspace_id, name, created_by) values ($1,'p',$2) returning id`, f.wsA.ID, u.ID).Scan(&parentID))
	must(t, f.s.DB.QueryRow(ctx, `insert into flutics.folders(workspace_id, parent_id, name, created_by) values ($1,$2,'c',$3) returning id`, f.wsA.ID, parentID, u.ID).Scan(&childID))
	_, err = f.s.DB.Exec(ctx, `insert into flutics.access_grants (org_id, scope_type, scope_id, subject_type, subject_id, role_id)
		values ($1,'folder',$2,'user',$3,$4) on conflict do nothing`, f.org, parentID, u.ID, builder)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.workspaces set grants_epoch = grants_epoch + 1 where id = $1`, f.wsA.ID)
	must(t, err)

	base, err := rbac.Effective(ctx, f.s.DB, u.ID, f.wsA.ID)
	must(t, err)
	if base.Has(rbac.AppsExecute) {
		t.Fatal("folder grant must not apply without folder scope")
	}
	inFolder, err := rbac.EffectiveInFolder(ctx, f.s.DB, u.ID, f.wsA.ID, &childID)
	must(t, err)
	if !inFolder.Has(rbac.AppsExecute) {
		t.Fatalf("expected builder perms via ancestor folder grant: %v", inFolder.List())
	}
}

func TestConnectionGrantUseEnforced(t *testing.T) {
	f := setup(t)
	f.s.Cfg.GrantsV2 = config.GrantsV2Read
	rbac.SetGrantsV2Mode(config.GrantsV2Read)
	t.Cleanup(func() {
		rbac.SetGrantsV2Mode("")
		rbac.InvalidateEffectiveCache()
	})

	u, err := f.s.CreateUser(ctx, f.org, "conn-u@t.test", "cu", "password-123", "local", nil)
	must(t, err)
	must(t, f.s.AddMember(ctx, f.wsA.ID, u.ID, "local"))
	member := f.s.BuiltinRoleID(ctx, "Member")
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", u.ID, []string{member}))

	// Any global connection row works; use first or create minimal.
	var connID string
	if err := f.s.DB.QueryRow(ctx, `select id from flutics.connections limit 1`).Scan(&connID); err != nil {
		must(t, f.s.DB.QueryRow(ctx, `insert into flutics.connections(name, kind, account, oauth_client_id, availability, created_by)
			values ('warehouse','snowflake','acct','client','all',$1) returning id`, f.owner.ID).Scan(&connID))
	}
	_, err = f.s.DB.Exec(ctx, `insert into flutics.connection_grants(connection_id, org_id, subject_type, subject_id, permission)
		values ($1,$2,'user',$3,'connections:use') on conflict do nothing`, connID, f.org, u.ID)
	must(t, err)

	perms, err := rbac.EffectiveForConnection(ctx, f.s.DB, u.ID, f.wsA.ID, connID)
	must(t, err)
	if !perms.Has(rbac.ConnectionsUse) {
		t.Fatalf("connection grant union: %v", perms.List())
	}
}
