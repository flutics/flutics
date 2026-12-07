package core

import (
	"context"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/email"
	"github.com/flutics/flutics/internal/manifest"
)

// An email-only transaction (the platform send-email action) passes manifest
// validation, publishes, runs through the runtime, queues one outbox row and is
// delivered by the dispatcher.
const sendEmailApp = `
manifest: 1
name: Send Mail
slug: send-mail
toolchain: "2026.10"
actions:
  - id: send_email
    kind: transaction
    args:
      to: { type: text, required: true }
      name: { type: text, required: true }
    after_commit:
      - email:
          to: ["{{args.to}}"]
          subject: "Hello {{args.name}}"
          text: "Hi {{args.name}}"
`

type e2eSender struct {
	env email.Envelope
	raw []byte
	n   int
}

func (c *e2eSender) Send(_ context.Context, env email.Envelope, raw []byte) (string, error) {
	c.env, c.raw, c.n = env, raw, c.n+1
	return "250 ok", nil
}

func TestEmailOnlyTransactionEndToEnd(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true

	m, err := manifest.Parse([]byte(sendEmailApp))
	must(t, err)
	if res := manifest.Validate(m); !res.OK() {
		t.Fatalf("manifest validation: %+v", res.Errors)
	}

	_, err = f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "smtp.example.test", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{Enabled: true, UseInstanceSMTP: true, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{}}, f.owner.ID)
	must(t, err)
	pr, err := f.publish(t, f.wsA, f.owner, sendEmailApp)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send_email", map[string]any{"to": "bob@example.com", "name": "Bob"}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)

	var n int
	var status, subj string
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.email_outbox where workspace_id=$1 and app_slug='send-mail'`, f.wsA.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("outbox rows = %d, want 1", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select status, subject from flutics.email_outbox where workspace_id=$1 and app_slug='send-mail'`, f.wsA.ID).Scan(&status, &subj))
	if status != "queued" || subj != "Hello Bob" {
		t.Fatalf("outbox status=%q subject=%q", status, subj)
	}

	sender := &e2eSender{}
	f.s.runEmailBatch(ctx, "node-a", sender)
	if sender.n != 1 || len(sender.env.To) != 1 || sender.env.To[0] != "bob@example.com" || sender.env.From != "notify@example.com" {
		t.Fatalf("delivery: %d sends, env=%+v", sender.n, sender.env)
	}
	if !strings.Contains(string(sender.raw), "Hi Bob") {
		t.Fatalf("body missing from message: %q", sender.raw)
	}
	must(t, f.s.DB.QueryRow(ctx, `select status from flutics.email_outbox where workspace_id=$1 and app_slug='send-mail'`, f.wsA.ID).Scan(&status))
	if status != "sent" {
		t.Fatalf("status after delivery = %q", status)
	}
}
