package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestWebhookTransportErrorRedactsURLSecrets(t *testing.T) {
	raw := "https://top-secret-token@hooks.example.com/path?token=abc"
	err := webhookTransportErr(&url.Error{Op: "Get", URL: raw, Err: fmt.Errorf("connection refused")})
	msg := err.Error()
	if strings.Contains(msg, "top-secret-token") || strings.Contains(msg, "token=abc") {
		t.Fatalf("leaked URL material: %q", msg)
	}
	if !strings.Contains(msg, "hooks.example.com") {
		t.Fatalf("expected host only: %q", msg)
	}
}

func TestWebhookSecretEscapeJSONAndURL(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "hook", vault.PutInput{
		Value: []byte(`say"hello\path?x`), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{Secrets: []*manifest.SecretRef{{Name: "hook"}}}}
	req := &manifest.WebhookRequest{
		URL:     "https://example.com/{{secret:hook}}/tail",
		Headers: map[string]string{"Authorization": "Bearer {{secret:hook}}"},
		Body:    map[string]any{"k": "{{secret:hook}}"},
	}
	target, body, headers, _, slots, slotCtx, err := renderWebhookRequest(req, nil)
	must(t, err)
	target, err = f.s.applySecretMarkers(ctx, rt, target, slots, slotCtx, "webhook")
	must(t, err)
	if strings.Contains(target, "?") && strings.Contains(target, "hello") {
		t.Fatalf("unescaped url secret: %q", target)
	}
	bodyStr, err := f.s.applySecretMarkers(ctx, rt, string(body), slots, slotCtx, "webhook")
	must(t, err)
	if !strings.Contains(bodyStr, `\"`) {
		t.Fatalf("json body should escape quotes: %q", bodyStr)
	}
	h, err := f.s.applySecretMarkers(ctx, rt, headers["Authorization"], slots, slotCtx, "webhook")
	must(t, err)
	if strings.Contains(h, "\n") {
		t.Fatal("header must not contain newlines")
	}
}

func TestEmailRowValueContainingPlaceholderText(t *testing.T) {
	vals := map[string]string{"row.label": "Bob {{row.zzz}}"}
	subj, err := renderEmailTemplate("Hi {{row.label}}", vals, false)
	must(t, err)
	if subj != "Hi Bob {{row.zzz}}" {
		t.Fatalf("got %q", subj)
	}
	subj2, _, _, err := resolveEmailContent(&manifest.EmailStep{
		Subject: "Hi {{row.label}}",
		Text:    "Body",
	}, nil, vals, nil)
	must(t, err)
	if subj2 != "Hi Bob {{row.zzz}}" {
		t.Fatalf("resolveEmailContent subject got %q", subj2)
	}
}

func TestEmailAttachmentConcurrentConsume(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, fileMailApp)
	must(t, err)
	policy, err := f.s.UploadPolicyFor(ctx, pr.App.ID, "send", "doc")
	must(t, err)
	upID, err := f.s.StageUpload(ctx, pr.App.ID, "send", "doc", "x.txt", "text/plain", strings.NewReader("data"), policy, f.ident(t, f.owner, f.wsA))
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	em := &manifest.EmailStep{Attachments: []manifest.EmailAttachment{{File: "doc"}}}
	args := map[string]any{"doc": upID}
	argMap := map[string]*manifest.Arg{"doc": {Type: "file"}}
	id := f.ident(t, f.owner, f.wsA)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tx, err := f.s.DB.Begin(ctx)
			if err != nil {
				errs <- err
				return
			}
			_, err = f.s.buildEmailAttachments(ctx, tx, rt, em, argMap, args, nil, id)
			if err != nil {
				errs <- err
				_ = tx.Rollback(ctx)
				return
			}
			errs <- tx.Commit(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	var used, other error
	for e := range errs {
		if e != nil && strings.Contains(e.Error(), "upload already used") {
			if used == nil {
				used = e
			} else {
				other = e
			}
		} else if e != nil {
			other = e
		}
	}
	if used == nil {
		t.Fatalf("expected one upload already used, got used=%v other=%v", used, other)
	}
}
