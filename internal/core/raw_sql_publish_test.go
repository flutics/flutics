package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func rawSQLManifest(slug, field, stmt string) string {
	if stmt == "" {
		stmt = "select 1"
	}
	return fmt.Sprintf(`manifest: 1
name: Raw
slug: %s
tables:
  items:
    columns: { title: { type: text } }
    %s:
      - "%s"
    rls:
      select: "true"
      insert: "true"
`, slug, field, stmt)
}

func TestPublishRawSQLBuilderRefusedEachField(t *testing.T) {
	f := setup(t)
	perms := f.perms(t, f.builder, f.wsA)
	for _, field := range []string{"hooks", "migrate", "post_migrate"} {
		slug := "raw-b-" + strings.ReplaceAll(field, "_", "-")
		yaml := rawSQLManifest(slug, field, "select 1")
		_, err := f.s.Publish(ctx, PublishInput{
			WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: f.builder.ID, Perms: perms, Trigger: "test",
		})
		if err == nil || status(err) != 403 || !strings.Contains(err.Error(), "tables.items."+field) {
			t.Fatalf("%s without flag: %v", field, err)
		}
		_, err = f.s.Publish(ctx, PublishInput{
			WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: f.builder.ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
		})
		if err == nil || status(err) != 403 {
			t.Fatalf("%s builder with flag: %v", field, err)
		}
	}
}

func TestPublishRawSQLInstanceAdminNeedsFlag(t *testing.T) {
	f := setup(t)
	yaml := rawSQLManifest("raw-admin-flag", "hooks", "select 1")
	perms := f.perms(t, f.owner, f.wsA)
	_, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: perms, Trigger: "test",
	})
	if err == nil || status(err) != 403 {
		t.Fatalf("admin without flag: %v", err)
	}
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
	})
	must(t, err)
}

func TestPublishNoRawSQLBuilderOK(t *testing.T) {
	f := setup(t)
	yaml := `manifest: 1
name: Plain
slug: raw-plain
tables:
  items:
    columns: { title: { type: text } }
    rls:
      select: "true"
      insert: "true"
`
	_, err := f.publish(t, f.wsA, f.builder, yaml)
	must(t, err)
}

func TestPublishRawSQLDryRunNotGated(t *testing.T) {
	f := setup(t)
	yaml := rawSQLManifest("raw-dry", "hooks", "select 1")
	perms := f.perms(t, f.builder, f.wsA)
	res, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: perms, Trigger: "test", DryRun: true,
	})
	if err != nil || res == nil || res.Plan == nil {
		t.Fatalf("dry run: %v res=%v", err, res)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.apps where slug = 'raw-dry'`).Scan(&n))
	if n != 0 {
		t.Fatalf("dry run stored app row: %d", n)
	}
}

func TestPublishRawSQLRefusalNoStorage(t *testing.T) {
	f := setup(t)
	yaml := rawSQLManifest("raw-nostore", "hooks", "select 1")
	perms := f.perms(t, f.builder, f.wsA)
	_, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: perms, Trigger: "test",
	})
	if err == nil {
		t.Fatal("expected refusal")
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.apps where slug = 'raw-nostore'`).Scan(&n))
	if n != 0 {
		t.Fatalf("app row created: %d", n)
	}
}

func TestPublishRawSQLGitAndMCPTriggersRefused(t *testing.T) {
	f := setup(t)
	yaml := rawSQLManifest("raw-trig", "hooks", "select 1")
	perms := f.perms(t, f.owner, f.wsA)
	for _, trig := range []string{"git", "mcp"} {
		_, err := f.s.Publish(ctx, PublishInput{
			WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: perms, Trigger: trig, AllowRawSQL: true,
		})
		if err == nil || status(err) != 403 {
			t.Fatalf("trigger %s: %v", trig, err)
		}
	}
}

func TestPublishRawSQLMarketplaceVerifiedOK(t *testing.T) {
	f := setup(t)
	yaml := rawSQLManifest("raw-mp", "hooks", "select 1")
	perms := f.perms(t, f.builder, f.wsA)
	_, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: perms, Trigger: "test", MarketplaceVerified: true,
	})
	must(t, err)
}

func TestPublishRawSQLAuditMetadata(t *testing.T) {
	f := setup(t)
	stmt := "create function {schema}.noop() returns void language sql as 'select 1'"
	yaml := rawSQLManifest("raw-audit", "hooks", stmt)
	_, err := f.publishAllowRaw(t, f.wsA, f.owner, yaml)
	must(t, err)
	_, details, st := latestPublishAudit(t, f, "raw-audit")
	if st != nil {
		t.Fatalf("unexpected error audit http %v", st)
	}
	wantSHA := sha256.New()
	wantSHA.Write([]byte("items\nhooks\n" + stmt + "\n"))
	if details["raw_sql_authorized_by"] != rawSQLAuthInstanceAdmin {
		t.Fatalf("authorized_by: %+v", details)
	}
	if details["raw_sql_sha256"] != hex.EncodeToString(wantSHA.Sum(nil)) {
		t.Fatalf("sha: %+v", details)
	}
}

func TestPublishCellModeAdminFlagRefused(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	yaml := rawSQLManifest("raw-cell", "hooks", "select 1")
	perms := f.perms(t, f.owner, f.wsA)
	_, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
	})
	if err == nil || status(err) != 403 || !strings.Contains(err.Error(), "hosted Flutics") {
		t.Fatalf("cell flag: %v", err)
	}
}

func TestPublishCellModeMarketplaceVerified(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	yaml := rawSQLManifest("raw-cell-mp", "hooks", "select 1")
	perms := f.perms(t, f.builder, f.wsA)
	_, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
		ActorID: f.builder.ID, Perms: perms, Trigger: "test", MarketplaceVerified: true,
	})
	must(t, err)
}
