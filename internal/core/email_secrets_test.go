package core

import (
	"context"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/vault"
)

// captureSender keeps the built message so a test can assert what a recipient
// would actually see.
type captureSender struct{ raw []byte }

func (c *captureSender) Send(ctx context.Context, env email.Envelope, raw []byte) (string, error) {
	c.raw = raw
	return "250 ok", nil
}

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
// looks like a secret marker must be sent literally. This drives the real
// delivery path, so swapping the resolve and branding calls fails the test.
func TestEmailSecretMarkerInBrandingIsLiteral(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true
	name := "smtp_sig"
	const secret = "sup3r-s3cret"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte(secret), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	app := createAppWithManifest(t, f, "brand-mail", "secrets:\n  - name: "+name+"\n")
	_, err = f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.UpdateInstanceBranding(ctx, f.owner.ID, InstanceBranding{CompanyName: "{{secret:" + name + "}}"})
	must(t, err)

	// The queued content carries the app's marker; the branding carries its own.
	_, err = f.s.DB.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,$2,'brand-1','notify@example.com', ARRAY['u@example.com'], 's', 'sig: {{secret:`+name+`}}', '<m@x>')`, f.wsA.ID, app)
	must(t, err)
	var id string
	must(t, f.s.DB.QueryRow(ctx, `select id from meadow.email_outbox where workspace_id=$1 and idempotency_key='brand-1'`, f.wsA.ID).Scan(&id))
	_, err = f.s.DB.Exec(ctx, `update meadow.email_outbox set status='sending', locked_by='test-node' where id=$1`, id)
	must(t, err)

	sender := &captureSender{}
	f.s.deliverEmail(ctx, id, "test-node", sender)
	if sender.raw == nil {
		var st, lastErr string
		_ = f.s.DB.QueryRow(ctx, `select status, coalesce(last_error,'') from meadow.email_outbox where id=$1`, id).Scan(&st, &lastErr)
		t.Fatalf("nothing was sent; status=%s err=%s", st, lastErr)
	}
	sent := string(sender.raw)
	// The manifest-authored marker resolved.
	if !strings.Contains(sent, secret) {
		t.Fatalf("the app's own marker should resolve; got %q", sent)
	}
	// The branding marker stayed literal instead of resolving a second time.
	if strings.Count(sent, secret) != 1 {
		t.Fatalf("branding text was resolved as a marker; secret appears %d times", strings.Count(sent, secret))
	}
	if !strings.Contains(sent, "{{secret:"+name+"}}") {
		t.Fatalf("branding marker should be sent literally, got %q", sent)
	}
}

// createAppWithManifest publishes a minimal app// createAppWithManifest publishes a minimal app with extra top-level YAML lines,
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
