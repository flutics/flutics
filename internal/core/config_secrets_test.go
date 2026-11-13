package core

import (
	"fmt"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/configfile"
	"github.com/meadow-platform/meadow/internal/vault"
)

func secretFromEnv(name, env string) string {
	return `
apiVersion: meadow/v1
secrets:
  - name: ` + name + `
    value:
      from_env: ` + env + `
`
}

func TestApplySecretFromEnv(t *testing.T) {
	f := setup(t)
	t.Setenv("SNOWFLAKE_PASSWORD", "placeholder-value-one")

	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD")), false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "snowflake"); c == nil || c.Action != "create" {
		t.Fatalf("secret change: %+v", res.Changes)
	}

	got, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-value-one" {
		t.Fatalf("stored value: %q", got)
	}

	// The value must never appear in the plan output or the warnings.
	for _, c := range res.Changes {
		if strings.Contains(c.Detail, "placeholder-value-one") {
			t.Fatalf("value leaked into the plan: %+v", c)
		}
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "placeholder-value-one") {
			t.Fatalf("value leaked into a warning: %q", w)
		}
	}

	// Re-applying the same value is a noop, not a version bump.
	again, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD")), false)
	must(t, err)
	if c := changeFor(again.Changes, "secret", "snowflake"); c == nil || c.Action != "noop" {
		t.Fatalf("second apply should be noop: %+v", again.Changes)
	}
	_, meta, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if meta.Version != 1 {
		t.Fatalf("noop apply bumped the version: %d", meta.Version)
	}

	// A changed variable rotates the value.
	t.Setenv("SNOWFLAKE_PASSWORD", "placeholder-value-two")
	rotated, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD")), false)
	must(t, err)
	if c := changeFor(rotated.Changes, "secret", "snowflake"); c == nil || c.Action != "update" {
		t.Fatalf("rotation should update: %+v", rotated.Changes)
	}
	got, _, err = f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-value-two" {
		t.Fatalf("rotated value: %q", got)
	}
}

// An unset or empty variable is not an error and must never clear a stored
// secret: a CI run without the credential exported still applies the rest.
func TestApplySecretMissingEnvKeepsStoredValue(t *testing.T) {
	f := setup(t)
	t.Setenv("SNOWFLAKE_PASSWORD", "placeholder-keep")
	doc := parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD"))
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)

	t.Setenv("SNOWFLAKE_PASSWORD", "")
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "snowflake"); c != nil && c.Action != "noop" {
		t.Fatalf("empty variable must not plan a change: %+v", c)
	}
	got, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-keep" {
		t.Fatalf("stored value was cleared: %q", got)
	}
}

// A declared secret that does not exist yet, with no variable to read, is a
// warning rather than a failure so one missing credential cannot block an apply.
func TestApplySecretMissingEnvIsAWarning(t *testing.T) {
	f := setup(t)
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("absent", "NOT_SET_ANYWHERE")), false)
	must(t, err)
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	var found bool
	for _, w := range res.Warnings {
		if strings.Contains(w, "absent") && strings.Contains(w, "NOT_SET_ANYWHERE") {
			found = true
		}
	}
	if !found {
		t.Fatalf("want a warning naming the missing variable, got %+v", res.Warnings)
	}
}

// Metadata-only entries patch the secret without touching its value, and must
// not downgrade a stored kind to generic.
func TestApplySecretMetadataOnlyKeepsValueAndKind(t *testing.T) {
	f := setup(t)
	_, err := f.s.PutWorkspaceSecret(ctx, f.wsA.ID, "api_key", SecretPutInput{
		Value: []byte("placeholder-api-key"), Kind: "api_key",
	}, f.owner.ID)
	must(t, err)

	doc := parseConfig(t, `
apiVersion: meadow/v1
secrets:
  - name: api_key
    description: rotated quarterly
`)
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "api_key"); c == nil || c.Action != "update" {
		t.Fatalf("metadata change: %+v", res.Changes)
	}

	got, meta, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "api_key")
	must(t, err)
	if string(got) != "placeholder-api-key" {
		t.Fatalf("value changed: %q", got)
	}
	if meta.Kind != "api_key" {
		t.Fatalf("kind downgraded to %q", meta.Kind)
	}
	if meta.Description != "rotated quarterly" {
		t.Fatalf("description: %q", meta.Description)
	}
	if meta.Version != 1 {
		t.Fatalf("metadata-only bump versioned the secret: %d", meta.Version)
	}
}

// Values must not be representable in the file at all.
func TestParseRejectsPlainSecretValues(t *testing.T) {
	if _, err := configfile.Parse([]byte(`
apiVersion: meadow/v1
secrets:
  - name: snowflake
    value: plaintext-should-be-rejected
`)); err == nil {
		t.Fatal("plain value accepted; it would land in git")
	}
}

func TestExportNeverIncludesSecretValues(t *testing.T) {
	f := setup(t)
	_, err := f.s.PutWorkspaceSecret(ctx, f.wsA.ID, "snowflake", SecretPutInput{
		Value: []byte("placeholder-never-export"), Kind: "password", Description: "Snowflake key",
	}, f.owner.ID)
	must(t, err)

	exported, err := f.s.ExportWorkspaceConfig(ctx, f.wsA.ID, f.wsA.Slug)
	must(t, err)
	if len(exported.Document.Secrets) != 1 {
		t.Fatalf("secrets: %+v", exported.Document.Secrets)
	}
	sc := exported.Document.Secrets[0]
	if sc.Name != "snowflake" || sc.Kind != "password" || sc.Description != "Snowflake key" {
		t.Fatalf("metadata missing: %+v", sc)
	}
	if sc.Value != nil {
		t.Fatalf("export carried a value pointer: %+v", sc.Value)
	}

	// Round-trip: an export applies back as a noop, with the stored value intact.
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, exported.Document, false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "snowflake"); c == nil || c.Action != "noop" {
		t.Fatalf("export should re-apply as noop: %+v", res.Changes)
	}
	got, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-never-export" {
		t.Fatalf("value changed by round-trip: %q", got)
	}
}

// The audit trail must record that a secret changed without recording what it
// became: a value-bearing audit row would leak the credential into a table that
// is readable by workspace admins.
func TestAuditLogCarriesNoSecretValue(t *testing.T) {
	f := setup(t)
	t.Setenv("SNOWFLAKE_PASSWORD", "placeholder-audit-canary")
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD")), false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "snowflake"); c == nil || c.Action != "create" {
		t.Fatalf("secret change: %+v", res.Changes)
	}

	for _, action := range []string{"secret.create", "secret.update", "config.apply"} {
		items, _, err := f.s.ListAudit(ctx, AuditFilter{WorkspaceID: f.wsA.ID, Action: action, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			blob := it.Action + " " + it.Target + " " + fmt.Sprint(it.Meta)
			if strings.Contains(blob, "placeholder-audit-canary") {
				t.Fatalf("secret value leaked into audit row %s: %+v", action, it)
			}
		}
	}
}
