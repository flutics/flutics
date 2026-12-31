package core

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/configfile"
	"github.com/flutics/flutics/internal/vault"
)

func secretFromEnv(name, env string) string {
	return `
apiVersion: flutics/v1
secrets:
  - name: ` + name + `
    value:
      from_env: ` + env + `
`
}

func TestApplySecretFromEnv(t *testing.T) {
	f := setup(t)
	f.s.Cfg.ConfigEnvAllowlist = []string{"SNOWFLAKE_PASSWORD"}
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
	f.s.Cfg.ConfigEnvAllowlist = []string{"SNOWFLAKE_PASSWORD"}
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
	f.s.Cfg.ConfigEnvAllowlist = []string{"NOT_SET_ANYWHERE"}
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

func TestConfigEnvAllowlistRefusesFromEnv(t *testing.T) {
	f := setup(t)
	msg := "environment variable NOT_IN_ALLOWLIST is not allowed in config files; export it where you run the Flutics CLI"
	doc := parseConfig(t, secretFromEnv("blocked", "NOT_IN_ALLOWLIST"))

	for _, set := range []bool{true, false} {
		if set {
			t.Setenv("NOT_IN_ALLOWLIST", "should-not-leak")
		} else {
			t.Setenv("NOT_IN_ALLOWLIST", "")
		}
		_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
		if err == nil || !strings.Contains(err.Error(), msg) || strings.Contains(err.Error(), "should-not-leak") {
			t.Fatalf("set=%v: want refusal %q, got %v", set, msg, err)
		}
		_, err = f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, true)
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Fatalf("dry-run set=%v: want refusal, got %v", set, err)
		}
	}
	_, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "blocked")
	if err == nil || !errors.Is(err, vault.ErrNotFound) {
		t.Fatalf("secret storage: %v", err)
	}
}

func TestConfigEnvAllowlistCellModeRefusesFromEnv(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	f.s.Cfg.ConfigEnvAllowlist = []string{"SNOWFLAKE_PASSWORD"}
	t.Setenv("SNOWFLAKE_PASSWORD", "secret")
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD")), false)
	if err == nil || !strings.Contains(err.Error(), "hosted workspaces") {
		t.Fatalf("want hosted refusal, got %v", err)
	}
}

func TestConfigEnvAllowlistExactNameOnly(t *testing.T) {
	f := setup(t)
	f.s.Cfg.ConfigEnvAllowlist = []string{"MY_SECRET"}
	t.Setenv("MY_SECRET_SUFFIX", "x")
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, parseConfig(t, secretFromEnv("s", "MY_SECRET_SUFFIX")), false)
	if err == nil || !strings.Contains(err.Error(), "MY_SECRET_SUFFIX") {
		t.Fatalf("prefix/suffix name should be refused: %v", err)
	}
}

func TestConfigEnvAllowlistRefusalWritesNothing(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, `
apiVersion: flutics/v1
roles:
  - name: ConfigOnlyRole
    permissions: [apps:read]
secrets:
  - name: blocked
    value:
      from_env: NOT_ALLOWED
`)
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	if err == nil {
		t.Fatal("expected refusal")
	}
	roles, err := f.s.ListRoles(ctx, f.wsA.ID)
	must(t, err)
	for _, r := range roles {
		if r.Name == "ConfigOnlyRole" {
			t.Fatal("role was created despite secret refusal")
		}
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
apiVersion: flutics/v1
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
apiVersion: flutics/v1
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

func TestConfigEnvFromRequestStoredHosted(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	doc := parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD"))
	doc.ApplyEnv = map[string]string{"SNOWFLAKE_PASSWORD": "placeholder-hosted-cli"}
	res, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	if c := changeFor(res.Changes, "secret", "snowflake"); c == nil || c.Action != "create" {
		t.Fatalf("secret change: %+v", res.Changes)
	}
	got, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-hosted-cli" {
		t.Fatalf("stored value: %q", got)
	}
}

func TestConfigEnvFromRequestStoredWithoutAllowlist(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, secretFromEnv("snowflake", "SNOWFLAKE_PASSWORD"))
	doc.ApplyEnv = map[string]string{"SNOWFLAKE_PASSWORD": "placeholder-request-only"}
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	must(t, err)
	got, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "snowflake")
	must(t, err)
	if string(got) != "placeholder-request-only" {
		t.Fatalf("stored value: %q", got)
	}
}

func TestForbiddenConfigEnvVars(t *testing.T) {
	for _, env := range configfile.ForbiddenEnvVars {
		env := env
		t.Run(env, func(t *testing.T) {
			msg := "environment variable " + env + " cannot be referenced from config files"
			for _, cell := range []bool{true, false} {
				cell := cell
				t.Run(fmt.Sprintf("cell=%v", cell), func(t *testing.T) {
					f := setup(t)
					f.s.Cfg.Cell.Mode = cell
					doc := parseConfig(t, secretFromEnv("blocked", env))
					for _, set := range []bool{true, false} {
						if set {
							doc.ApplyEnv = map[string]string{env: "placeholder-forbidden"}
							t.Setenv(env, "placeholder-forbidden")
						} else {
							doc.ApplyEnv = nil
							t.Setenv(env, "")
						}
						for _, dry := range []bool{false, true} {
							_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, dry)
							if err == nil || !strings.Contains(err.Error(), msg) || strings.Contains(err.Error(), "placeholder-forbidden") {
								t.Fatalf("dry=%v set=%v: want %q, got %v", dry, set, msg, err)
							}
						}
					}
					_, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "blocked")
					if err == nil || !errors.Is(err, vault.ErrNotFound) {
						t.Fatalf("secret storage: %v", err)
					}
				})
			}
		})
	}
}

func TestForbiddenConfigEnvVarWebhookSignPrefix(t *testing.T) {
	f := setup(t)
	env := "FLUTICS_SECRET_MYSIGN"
	msg := "environment variable " + env + " cannot be referenced from config files"
	doc := parseConfig(t, secretFromEnv("blocked", env))
	_, err := f.s.ApplyWorkspaceConfig(ctx, f.wsA.ID, f.owner.ID, doc, false)
	if err == nil || !strings.Contains(err.Error(), msg) {
		t.Fatalf("want %q, got %v", msg, err)
	}
}

// The audit trail must record that a secret changed without recording what it
// became: a value-bearing audit row would leak the credential into a table that
// is readable by workspace admins.
func TestAuditLogCarriesNoSecretValue(t *testing.T) {
	f := setup(t)
	f.s.Cfg.ConfigEnvAllowlist = []string{"SNOWFLAKE_PASSWORD"}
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
