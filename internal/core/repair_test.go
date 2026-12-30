package core

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

func TestRepairDatabaseRestoresAppRole(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	appID := res.App.ID
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, appID).Scan(&schema))
	role := schema + "_rt"

	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunQuery(ctx, appID, "list_notes", nil, alice); err != nil {
		t.Fatalf("before repair: %v", err)
	}

	_, err = f.s.DB.Exec(ctx, `select 1 from pg_roles where rolname = $1`, role)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `drop owned by `+manifest.QuoteIdent(role))
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `drop role `+manifest.QuoteIdent(role))
	must(t, err)

	if _, err := f.s.RunQuery(ctx, appID, "list_notes", nil, alice); err == nil {
		t.Fatal("expected query to fail without app role")
	}

	n, err := f.s.RepairDatabase(ctx, nil)
	must(t, err)
	if n != 1 {
		t.Fatalf("repaired %d apps, want 1", n)
	}
	var exists bool
	must(t, f.s.DB.QueryRow(ctx, `select exists(select 1 from pg_roles where rolname = $1)`, role).Scan(&exists))
	if !exists {
		t.Fatal("role not recreated")
	}
	if _, err := f.s.RepairDatabase(ctx, nil); err != nil {
		t.Fatalf("second repair: %v", err)
	}
	if _, err := f.s.RunQuery(ctx, appID, "list_notes", nil, alice); err != nil {
		t.Fatalf("after repair: %v", err)
	}
}

// Repair must recreate export-view ownership when the server role is a member of
// app roles without inheriting them (cell-style migrators).
func TestRepairDatabaseExportViewsNoInherit(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmWithExport)
	must(t, err)
	var role string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name || '_rt' from flutics.apps where slug = 'crm'`).Scan(&role))
	_, err = f.s.DB.Exec(ctx, `grant "`+role+`" to current_user with inherit false`)
	must(t, err)
	if _, err := f.s.RepairDatabase(ctx, nil); err != nil {
		t.Fatalf("repair: %v", err)
	}
}

func TestBackupScriptParses(t *testing.T) {
	root := filepath.Join("..", "..")
	script := filepath.Join(root, "scripts", "backup.sh")
	if err := exec.Command("bash", "-n", script).Run(); err != nil {
		t.Fatalf("bash -n %s: %v", script, err)
	}
}
