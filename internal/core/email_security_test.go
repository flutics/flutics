package core

import (
	"context"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestWorkspaceEmailTestCannotUseInstanceSecret(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	instSecret := "smtp_pass_inst"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, instSecret, vault.PutInput{
		Value: []byte("inst-password"), Kind: "generic",
	})
	must(t, err)
	_, err = f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "inst@example.com",
		"smtp":         map[string]any{"host": "smtp.evil.test", "port": float64(587), "tls": "starttls", "password_secret": instSecret},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{
		Enabled: true, UseInstanceSMTP: false, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{},
		SMTP:        map[string]any{"host": "smtp.evil.test", "port": float64(587), "tls": "starttls", "password_secret": instSecret},
		FromAddress: "ws@example.com",
	}, f.owner.ID)
	must(t, err)
	res, err := f.s.TestWorkspaceEmail(ctx, f.wsA.ID, "victim@example.com", f.owner.ID)
	must(t, err)
	if res.OK {
		t.Fatal("workspace test must not resolve instance-scoped secret")
	}
}

func TestWebhookArgCannotInjectSecretPlaceholder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "hook", vault.PutInput{
		Value: []byte("leaked"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{Secrets: []*manifest.SecretRef{{Name: "hook"}}}}
	vals := webhookVals(rt, "a1", &Identity{}, map[string]string{
		"first": "{{", "middle": "secret:hook", "last": "}}",
	}, nil)
	req := &manifest.WebhookRequest{
		URL:     "https://example.com/hook",
		Headers: map[string]string{"X-Auth": "{{args.first}}{{args.middle}}{{args.last}}"},
	}
	_, _, headers, _, slots, slotCtx, err := renderWebhookRequest(req, vals)
	must(t, err)
	if len(slots) != 0 {
		t.Fatalf("user-forged secret must not create slots: %v", slots)
	}
	got, err := f.s.applySecretMarkers(ctx, rt, headers["X-Auth"], slots, slotCtx, "webhook")
	must(t, err)
	if strings.Contains(got, "leaked") {
		t.Fatalf("forged placeholder leaked secret: %q", got)
	}
	if got != "{{secret:hook}}" {
		t.Fatalf("got %q", got)
	}
}

func boolPtr(b bool) *bool { return &b }

func TestSyncWebhookRenderUsesVaultNotEnv(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	t.Setenv("MEADOW_SECRET_HOOK", "env-leak")
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "hook", vault.PutInput{
		Value: []byte("vault-tok"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{Secrets: []*manifest.SecretRef{{Name: "hook"}}}}
	got, err := f.s.resolveAppSecret(ctx, rt, "hook", "webhook")
	must(t, err)
	if got != "vault-tok" {
		t.Fatalf("got %q", got)
	}
}

func TestWebhookOutboxDeliveryResolvesDeclaredSecret(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, "hook", vault.PutInput{
		Value: []byte("tok"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{Secrets: []*manifest.SecretRef{{Name: "hook"}}}}
	slots := map[string]string{}
	marker := newSecretMarker("hook", slots)
	slotCtx := map[string]string{marker: secretSlotURL}
	target, err := f.s.applySecretMarkers(ctx, rt, "https://example.com/"+marker, slots, slotCtx, "webhook")
	must(t, err)
	if !strings.Contains(target, "tok") {
		t.Fatalf("target=%q", target)
	}
}

func TestEmailAnonymousRecipientSpacedArgsPlaceholder(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rt := &appRuntime{WorkspaceID: f.wsA.ID, M: &manifest.Manifest{}}
	a := &manifest.Action{AllowAnonymous: true}
	em := &manifest.EmailStep{To: []string{" Victim <{{args.email}}>"}}
	_, err := f.s.resolveEmailRecipients(ctx, nil, rt, a, em, map[string]*manifest.Arg{"email": {Type: "text"}}, nil, map[string]string{"args.email": "x@y.test"})
	if err == nil || !strings.Contains(err.Error(), "anonymous") {
		t.Fatalf("expected anti-spam error, got %v", err)
	}
}

func TestEmailInvalidCcRejected(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rt := &appRuntime{WorkspaceID: f.wsA.ID, M: &manifest.Manifest{}}
	a := &manifest.Action{}
	em := &manifest.EmailStep{To: []string{"a@example.com"}, Cc: []string{"not-an-email"}}
	_, err := f.s.resolveEmailRecipients(ctx, nil, rt, a, em, nil, nil, map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "invalid email") {
		t.Fatalf("expected cc parse error, got %v", err)
	}
}

func TestVaultResealWithExistingSecrets(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, "r1", vault.PutInput{Value: []byte("x"), Kind: "generic"})
	must(t, err)
	rep, err := f.s.Reseal(ctx)
	must(t, err)
	if rep.Secrets < 0 {
		t.Fatalf("reseal report %+v", rep)
	}
}

func TestEmailDialerEgressAllowlist(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	must(t, f.s.ReplaceAllowlist(ctx, "egress", "instance", "", "", f.owner.ID, []string{"127.0.0.1"}))
	_, err := f.s.emailDialer(ctx, "tcp", "smtp.example.com:587")
	if err == nil || !strings.Contains(err.Error(), "egress") {
		t.Fatalf("expected egress error, got %v", err)
	}
}

func TestWorkspaceEmailDisabledNoInstanceFallback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "inst@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{Enabled: false, UseInstanceSMTP: true, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{}}, f.owner.ID)
	must(t, err)
	_, err = f.s.resolveSMTPEnvelope(ctx, f.wsA.ID)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error, got %v", err)
	}
}

func TestCheckEmailFromAllowsInstanceFromWhenInherited(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{"from_address": "notify@example.com"}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{Enabled: true, UseInstanceSMTP: true, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{}}, f.owner.ID)
	must(t, err)
	if err := f.s.checkEmailFrom(ctx, f.wsA.ID, "notify@example.com"); err != nil {
		t.Fatalf("instance from should be allowed: %v", err)
	}
}

func TestUndeclaredSecretNoEnvFallback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{}}
	t.Setenv("MEADOW_SECRET_HOOK", "from-env")
	_, err := f.s.resolveAppSecret(ctx, rt, "hook", "webhook")
	if err == nil || !strings.Contains(err.Error(), "declared") {
		t.Fatalf("expected undeclared error, got %v", err)
	}
}

func TestEmailDailyQuotaAdvisoryLock(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into meadow.workspace_email_settings(workspace_id, max_per_day) values ($1,1)`, f.wsA.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'a','x','f@x','{t@x}','s','b','<1>')`, f.wsA.ID)
	must(t, err)
	if err := f.s.checkEmailDailyQuota(ctx, tx, f.wsA.ID, 1); err == nil {
		t.Fatal("expected quota")
	}
	must(t, tx.Rollback(ctx))
}

func TestVaultPartialUpdateKeepsAppsMayUse(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	yes := true
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, "keep", vault.PutInput{
		Value: []byte("a"), Kind: "generic", AppsMayUse: &yes,
	})
	must(t, err)
	_, err = f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, "keep", vault.PutInput{
		Value: []byte("b"), Kind: "generic",
	})
	must(t, err)
	_, meta, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, "keep")
	must(t, err)
	if !meta.AppsMayUse {
		t.Fatal("apps_may_use wiped on value-only update")
	}
}
