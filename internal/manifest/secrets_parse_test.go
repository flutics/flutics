package manifest

import "testing"

// secrets: and email_templates: are documented and in schema.json, but used to
// be rejected by the strict key check because rawManifest did not declare them.
func TestParseSecretsAndEmailTemplates(t *testing.T) {
	m := mustParse(t, `manifest: 1
name: Secret Mail
slug: secret-mail
version: 1.0.0
secrets:
  - name: hook_token
    description: Outbound webhook token
  - name: smtp_pass
email_templates:
  - id: welcome
    subject: Hello
    text: "sig {{secret:hook_token}}"
tables:
  items:
    columns:
      title: { type: text }
    rls:
      select: "true"
`)
	if len(m.Secrets) != 2 {
		t.Fatalf("secrets = %d, want 2", len(m.Secrets))
	}
	if m.Secrets[0].Name != "hook_token" || m.Secrets[0].Description != "Outbound webhook token" {
		t.Fatalf("secret[0] = %+v", m.Secrets[0])
	}
	if m.Secrets[1].Name != "smtp_pass" {
		t.Fatalf("secret[1] = %+v", m.Secrets[1])
	}
	if len(m.EmailTemplates) != 1 || m.EmailTemplates[0].ID != "welcome" {
		t.Fatalf("email_templates = %+v", m.EmailTemplates)
	}
}

func TestParseRejectsUnknownTopLevelKey(t *testing.T) {
	_, err := Parse([]byte(`manifest: 1
name: X
slug: x-app
version: 1.0.0
nope: 1
`))
	if err == nil {
		t.Fatal("unknown top-level key must still be rejected")
	}
}

// The schema sets additionalProperties: false on these entries, so the parser
// must reject a misspelled nested key instead of silently ignoring it.
func TestParseRejectsUnknownSecretAndTemplateKeys(t *testing.T) {
	for name, src := range map[string]string{
		"secrets": `manifest: 1
name: X
slug: x-app
version: 1.0.0
secrets:
  - name: hook
    descriptoin: typo
`,
		"email_templates": `manifest: 1
name: X
slug: x-app
version: 1.0.0
email_templates:
  - id: welcome
    subjekt: typo
`,
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Fatalf("%s: nested unknown key was accepted", name)
		}
	}
}
