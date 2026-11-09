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
// resolver emit an app secret they control the destination of. Both a complete
// marker in a value and a marker assembled from manifest text plus a value are
// refused, because only manifest-authored markers may reach the resolver.
func TestEmailSecretInjectionFromUserValue(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "smtp_sig"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte("sup3r-s3cret"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	app := createAppWithManifest(t, f, "inject-mail", "secrets:\n  - name: "+name+"\n")

	cases := []struct {
		name, text, value string
	}{
		{"whole marker as value", "{{args.body}}", "{{secret:" + name + "}}"},
		{"spaced marker as value", "{{args.body}}", "{{ secret:" + name + " }}"},
		{"marker embedded in value", "{{args.body}}", "hello {{secret:" + name + "}}"},
		// The manifest itself is inert text around the value; the value closes it
		// into a marker the send-time resolver would expand.
		{"marker assembled from manifest text", "{{secret:{{args.body}}}}", name},
		{"marker split across value and text", "{{secret:{{args.body}}", name + "}}"},
	}

	for _, tc := range cases {
		em := &manifest.EmailStep{To: []string{"attacker@example.com"}, Subject: "s", Text: tc.text}
		vals := map[string]string{"args.body": tc.value}
		_, _, _, err := resolveEmailContent(em, nil, vals, &manifest.Manifest{})
		if err == nil {
			t.Fatalf("%s: rendered without error; the marker must be refused", tc.name)
		}
	}

	// Manifest-authored markers still reach the resolver untouched.
	em := &manifest.EmailStep{Subject: "s", Text: "sig: {{secret:" + name + "}}"}
	vals := map[string]string{"args.body": "ordinary text"}
	_, text, _, err := resolveEmailContent(em, nil, vals, &manifest.Manifest{})
	must(t, err)
	if text != "sig: {{secret:"+name+"}}" {
		t.Fatalf("manifest marker was altered: %q", text)
	}

	// And the resolver itself stays inert on a marker-free message.
	msg := &email.Message{Subject: "s", Text: "plain body"}
	must(t, f.s.resolveEmailSecrets(ctx, f.wsA.ID, app, msg))
	if strings.Contains(msg.Text, "sup3r-s3cret") {
		t.Fatalf("no marker present but a secret appeared: %q", msg.Text)
	}
}

// Fields that never reach the send-time resolver must not reject marker text:
// an idempotency key is data, not executable template source.
func TestEmailNonContentFieldsAcceptMarkerText(t *testing.T) {
	vals := map[string]string{"args.key": "{{secret:not_resolved_here}}"}
	out, err := renderEmailTemplate("{{args.key}}", vals, false)
	must(t, err)
	if out != "{{secret:not_resolved_here}}" {
		t.Fatalf("got %q", out)
	}
}
