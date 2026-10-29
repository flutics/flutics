package core

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/email/smtptest"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func TestEmailSMTPDispatchE2E(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true
	srv := &smtptest.Server{TLSMode: "starttls"}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	_, port := smtptest.HostPort(srv.Addr)
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(port), "tls": "starttls"},
	}, f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.DB.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'app','k1','notify@example.com', ARRAY['user@example.com'], 'subj','body','<m@x>')`, f.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	sender := &email.SMTP{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return net.Dial(network, address)
	}, InsecureSkipVerify: true}
	f.s.runEmailBatch(ctx, "test-node", sender)
	var st, errMsg string
	must(t, f.s.DB.QueryRow(ctx, `select status, coalesce(last_error,'') from meadow.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&st, &errMsg))
	if st != "sent" {
		t.Fatalf("status=%s err=%q msgs=%d", st, errMsg, srv.MessageCount())
	}
}

func TestEmailIdempotencyAndRollback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'a','idem','f@x','{t@x}','s','b','<1>')`, f.wsA.ID)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'a','idem','f@x','{t@x}','s','b','<2>') on conflict do nothing`, f.wsA.ID)
	must(t, err)
	must(t, tx.Rollback(ctx))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("rollback leaked rows %d", n)
	}
}

func TestEmailDailyQuota(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into meadow.workspace_email_settings(workspace_id, max_per_day) values ($1,1)`, f.wsA.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, created_at)
		values ($1,'a','x','f@x','{t@x}','s','b','<1>', now())`, f.wsA.ID)
	must(t, err)
	if err := f.s.checkEmailDailyQuota(ctx, tx, f.wsA.ID); err == nil {
		t.Fatal("expected quota")
	}
	must(t, tx.Rollback(ctx))
}

func TestEmailAntiSpamArgs(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rt := &appRuntime{WorkspaceID: f.wsA.ID, M: &manifest.Manifest{}}
	a := &manifest.Action{AllowAnonymous: true}
	em := &manifest.EmailStep{To: []string{"{{args.email}}"}}
	_, err := f.s.resolveEmailRecipients(ctx, nil, rt, a, em, map[string]*manifest.Arg{"email": {Type: "text"}}, nil, map[string]string{"args.email": "x@y.test"})
	if err == nil || !strings.Contains(err.Error(), "anonymous") {
		t.Fatalf("expected anti-spam error, got %v", err)
	}
}

func TestEmailRetentionDays(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into meadow.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, created_at)
		values ($1,'a','old','f@x','{t@x}','s','b','<1>', now() - interval '100 days')`, f.wsA.ID)
	must(t, err)
	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"email_days": 30}}, f.owner.ID)
	must(t, err)
	must(t, f.s.RetentionJob(ctx))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("old email row remains %d", n)
	}
}

func TestEmailRateLimitPerMinute(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into meadow.workspace_email_settings(workspace_id, max_per_minute) values ($1,1)`, f.wsA.ID)
	must(t, err)
	limit := f.s.emailMaxPerMinute(ctx, f.wsA.ID)
	if !f.s.Limiter.Allow(ctx, "email:"+f.wsA.ID, limit, time.Minute) {
		t.Fatal("first allow")
	}
	if f.s.Limiter.Allow(ctx, "email:"+f.wsA.ID, limit, time.Minute) {
		t.Fatal("second should block")
	}
}

func TestSmtpFromConfigRejectsPlainTLS(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.smtpFromConfig(ctx, f.wsA.ID, map[string]any{"smtp": map[string]any{"host": "h", "port": float64(25), "tls": "none"}}, true)
	if err == nil {
		t.Fatal("expected tls error")
	}
}
