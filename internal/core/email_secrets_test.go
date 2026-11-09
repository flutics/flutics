package core

import (
	"context"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestEmailSecretResolvedAtSendTime(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "smtp_sig"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte("sup3r-s3cret"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)

	// The app must declare the secret before it can be resolved.
	app := createAppWithManifest(t, f, "secret-mail", "secrets:\n  - name: "+name+"\n")

	msg := &email.Message{Subject: "hello", Text: "sig: {{secret:" + name + "}}"}
	must(t, f.s.resolveEmailSecrets(ctx, f.wsA.ID, app, msg))
	if msg.Text != "sig: sup3r-s3cret" {
		t.Fatalf("text=%q", msg.Text)
	}
	if strings.Contains(msg.Subject, "secret:") {
		t.Fatalf("subject=%q", msg.Subject)
	}
}

func TestEmailSecretUndeclaredFails(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	app := createAppWithManifest(t, f, "no-secret-mail", "")
	msg := &email.Message{Subject: "s", Text: "{{secret:not_declared}}"}
	err := f.s.resolveEmailSecrets(ctx, f.wsA.ID, app, msg)
	if err == nil {
		t.Fatal("undeclared secret must fail the delivery instead of sending the placeholder")
	}
	if msg.Text != "{{secret:not_declared}}" {
		t.Fatalf("failed resolution must leave the marker untouched, got %q", msg.Text)
	}
}

// Instance branding is configuration, not template source: a company name that
// looks like a secret marker must be sent literally instead of resolving.
func TestEmailSecretMarkerInBrandingIsLiteral(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "smtp_sig"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte("sup3r-s3cret"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	app := createAppWithManifest(t, f, "brand-mail", "secrets:\n  - name: "+name+"\n")

	// Mirrors deliverEmail: resolve manifest content first, brand afterwards.
	msg := &email.Message{Subject: "s", Text: "body"}
	must(t, f.s.resolveEmailSecrets(ctx, f.wsA.ID, app, msg))
	text, htmlBody := wrapEmailBranding("https://example.test", InstanceBranding{CompanyName: "{{secret:" + name + "}}"}, msg.Text, msg.HTML)

	if strings.Contains(text, "sup3r-s3cret") || strings.Contains(htmlBody, "sup3r-s3cret") {
		t.Fatalf("branding resolved a secret: text=%q html=%q", text, htmlBody)
	}
}

// createAppWithManifest publishes a minimal app with extra top-level YAML lines,
// so tests can add a secrets: block without hand-writing a whole manifest. The
// slug is derived so callers pass a valid 3-50 character identifier.
func createAppWithManifest(t *testing.T, f *fixture, slug, extra string) string {
	t.Helper()
	ctx := context.Background()
	mj := `manifest: 1
name: ` + slug + `
slug: ` + slug + `
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text }
    rls:
      select: "true"
` + extra
	app, err := f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(mj), Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test",
	})
	must(t, err)
	return app.App.Slug
}
