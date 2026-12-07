package core

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/email"
	"github.com/flutics/flutics/internal/email/smtptest"
	"github.com/flutics/flutics/internal/manifest"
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
	_, err = f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'app','k1','notify@example.com', ARRAY['user@example.com'], 'subj','body','<m@x>')`, f.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	sender := &email.SMTP{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return net.Dial(network, address)
	}, InsecureSkipVerify: true}
	f.s.runEmailBatch(ctx, "test-node", sender)
	var st, errMsg string
	must(t, f.s.DB.QueryRow(ctx, `select status, coalesce(last_error,'') from flutics.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&st, &errMsg))
	if st != "sent" {
		t.Fatalf("status=%s err=%q msgs=%d", st, errMsg, srv.MessageCount())
	}
}

func TestEmailIdempotencyAndRollback(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'a','idem','f@x','{t@x}','s','b','<1>')`, f.wsA.ID)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
		values ($1,'a','idem','f@x','{t@x}','s','b','<2>') on conflict do nothing`, f.wsA.ID)
	must(t, err)
	must(t, tx.Rollback(ctx))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("rollback leaked rows %d", n)
	}
}

func TestEmailDailyQuota(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into flutics.workspace_email_settings(workspace_id, max_per_day) values ($1,1)`, f.wsA.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, created_at)
		values ($1,'a','x','f@x','{t@x}','s','b','<1>', now())`, f.wsA.ID)
	must(t, err)
	if err := f.s.checkEmailDailyQuota(ctx, tx, f.wsA.ID, 1); err == nil {
		t.Fatal("expected quota")
	}
	must(t, tx.Rollback(ctx))
}

func TestEmailDispatchFiveInOneWake(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true
	srv := &smtptest.Server{TLSMode: "starttls"}
	must(t, srv.Start())
	defer srv.Close()
	_, port := smtptest.HostPort(srv.Addr)
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(port), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	for i := 0; i < 5; i++ {
		_, err = f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id)
			values ($1,'app',$2,'notify@example.com', ARRAY['user@example.com'], 'subj','body',$3)`, f.wsA.ID, fmt.Sprintf("k%d", i), fmt.Sprintf("<m%d@x>", i))
		must(t, err)
	}
	sender := &email.SMTP{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return net.Dial(network, address)
	}, InsecureSkipVerify: true}
	f.s.runEmailBatch(ctx, "batch-node", sender)
	if srv.MessageCount() != 5 {
		t.Fatalf("messages=%d", srv.MessageCount())
	}
	var sent int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.email_outbox where workspace_id=$1 and status='sent'`, f.wsA.ID).Scan(&sent))
	if sent != 5 {
		t.Fatalf("sent rows=%d", sent)
	}
}

func TestEmailDailyQuotaRecipientCardinality(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into flutics.workspace_email_settings(workspace_id, max_per_day) values ($1,3)`, f.wsA.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, cc_addrs, subject, text_body, message_id)
		values ($1,'a','one','f@x','{a@x,b@x}','{c@x}','s','b','<1>')`, f.wsA.ID)
	must(t, err)
	if err := f.s.checkEmailDailyQuota(ctx, tx, f.wsA.ID, 2); err == nil {
		t.Fatal("expected quota: 3 existing + 2 new > 3")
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
	if err == nil || !strings.Contains(err.Error(), "dynamic") {
		t.Fatalf("expected anti-spam error, got %v", err)
	}
}

func TestEmailRetentionDays(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, created_at)
		values ($1,'a','old','f@x','{t@x}','s','b','<1>', now() - interval '100 days')`, f.wsA.ID)
	must(t, err)
	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"email_days": 30}}, f.owner.ID)
	must(t, err)
	must(t, f.s.RetentionJob(ctx))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("old email row remains %d", n)
	}
}

func TestEmailRateLimitPerMinute(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, err := f.s.DB.Exec(ctx, `insert into flutics.workspace_email_settings(workspace_id, max_per_minute) values ($1,1)`, f.wsA.ID)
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

func TestEmailAttachmentLimits(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app", M: &manifest.Manifest{}}
	em := &manifest.EmailStep{}
	for i := 0; i < 6; i++ {
		em.Attachments = append(em.Attachments, manifest.EmailAttachment{File: "f"})
	}
	_, err := f.s.buildEmailAttachments(ctx, nil, rt, em, map[string]*manifest.Arg{"f": {Type: "file"}}, map[string]any{}, map[string]string{}, f.ident(t, f.owner, f.wsA))
	if err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("expected attachment limit error, got %v", err)
	}
}

type failSender struct {
	n   int
	err error
}

func (f *failSender) Send(ctx context.Context, env email.Envelope, raw []byte) (string, error) {
	f.n++
	return "", f.err
}

func TestEmailDispatchRetryBackoff(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, attempts)
		values ($1,'app','rb','notify@example.com', ARRAY['u@example.com'], 's','b','<m@x>', 1)`, f.wsA.ID)
	must(t, err)
	var id string
	must(t, f.s.DB.QueryRow(ctx, `select id from flutics.email_outbox where workspace_id=$1`, f.wsA.ID).Scan(&id))
	_, err = f.s.DB.Exec(ctx, `update flutics.email_outbox set status='sending', locked_by='test-node', attempts=1 where id=$1`, id)
	must(t, err)
	sender := &failSender{err: &email.TemporaryError{Msg: "451 try again"}}
	f.s.deliverEmail(ctx, id, "test-node", sender)
	var st, last string
	var next time.Time
	must(t, f.s.DB.QueryRow(ctx, `select status, coalesce(last_error,''), next_attempt_at from flutics.email_outbox where id=$1`, id).
		Scan(&st, &last, &next))
	if st != "queued" || last == "" || !next.After(time.Now()) {
		t.Fatalf("retry state st=%s err=%q next=%v", st, last, next)
	}
}

func TestInstanceEmailMailgunProvider(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, cfg := range []map[string]any{
		{"provider": "sendgrid"},
		{"provider": "mailgun", "mailgun": map[string]any{"url": "http://api.test/m", "api_key_secret": "k"}},
		{"provider": "mailgun", "mailgun": map[string]any{"url": "https://api.test/m"}}, // no key
	} {
		if _, err := f.s.SaveInstanceEmailSetting(ctx, cfg, f.owner.ID); statusOf(err) != 400 {
			t.Fatalf("%v = %v, want 400", cfg, err)
		}
	}
	good := map[string]any{"provider": "mailgun", "from_address": "a@t.test", "mailgun": map[string]any{"url": "https://api.test/m", "api_key_secret": "mg_key"}}
	v, err := f.s.SaveInstanceEmailSetting(ctx, good, f.owner.ID)
	must(t, err)
	mg, _ := v.Config["mailgun"].(map[string]any)
	if _, leaked := mg["api_key_secret"]; leaked || mg["api_key_secret_set"] != true {
		t.Fatalf("api key reference not redacted: %v", mg)
	}
	// Saving again without the reference keeps the stored one.
	_, err = f.s.SaveInstanceEmailSetting(ctx, map[string]any{"provider": "mailgun", "mailgun": map[string]any{"url": "https://api.test/m"}}, f.owner.ID)
	must(t, err)
	cur, _, _, _ := f.s.loadInstanceEmailConfig(ctx)
	if got := cur["mailgun"].(map[string]any)["api_key_secret"]; got != "mg_key" {
		t.Fatalf("stored key reference lost: %v", got)
	}
}
