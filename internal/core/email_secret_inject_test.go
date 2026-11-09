package core

import (
	"context"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/vault"
)

// A user who can supply an argument value must not be able to make the send-time
// resolver emit an app secret they control the destination of.
func TestEmailSecretInjectionFromUserValue(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "smtp_sig"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte("sup3r-s3cret"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	app := createAppWithManifest(t, f, "inject-mail", "secrets:\n  - name: "+name+"\n")

	// The victim app's template has no secret marker. An attacker submits the
	// marker itself as an argument value and controls where the mail goes.
	em := &manifest.EmailStep{To: []string{"attacker@example.com"}, Subject: "s", Text: "{{args.body}}"}

	for _, payload := range []string{
		"{{secret:" + name + "}}",
		"{{ secret:" + name + " }}", // whitespace is accepted by the resolver regex
		"hello {{secret:" + name + "}}",
	} {
		vals := map[string]string{"args.body": payload}
		_, _, _, err := resolveEmailContent(em, nil, vals, &manifest.Manifest{})
		if err == nil {
			t.Fatalf("payload %q was rendered; it must be rejected instead", payload)
		}
	}

	// And the resolver itself stays inert on a marker-free message.
	msg := &email.Message{Subject: "s", Text: "plain body"}
	must(t, f.s.resolveEmailSecrets(ctx, f.wsA.ID, app, msg))
	if strings.Contains(msg.Text, "sup3r-s3cret") {
		t.Fatalf("no marker present but a secret appeared: %q", msg.Text)
	}
}
