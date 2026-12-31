package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/email"
	"github.com/flutics/flutics/internal/email/smtptest"
	"github.com/flutics/flutics/internal/manifest"
)

const fileMailApp = `
manifest: 1
name: File Mail
slug: file-mail
toolchain: "2026.10"
uploads:
  enabled: true
actions:
  - id: send
    kind: insert_data
    table: notes
    args:
      doc: { type: file, mime_types: ["text/plain"], max_bytes: 20000000, allow_internal: true }
    rate_limit: 1000/min
tables:
  notes:
    columns:
      doc: { type: file }
    rls:
      select: "true"
      insert: "true"
`

const perRowMailApp = `
manifest: 1
name: Row Mail
slug: row-mail
toolchain: "2026.10"
tables:
  targets:
    columns:
      email: { type: text, required: true }
      label: { type: text }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: list_emails
    sql: select email, label from targets
    rate_limit: 1000/min
actions:
  - id: seed
    kind: insert_data
    table: targets
    args:
      email: { type: text }
      label: { type: text }
    after_commit:
      - email:
          to_query: list_emails
          per_row: true
          subject: "Hello {{row.label}}"
          text: "For {{row.label}}"
    rate_limit: 1000/min
`

func TestEmailAttachmentEnqueueConsumesInSameTx(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, fileMailApp)
	must(t, err)
	policy, err := f.s.UploadPolicyFor(ctx, pr.App.ID, "send", "doc", f.ident(t, f.owner, f.wsA))
	must(t, err)
	upID, err := f.s.StageUpload(ctx, pr.App.ID, "send", "doc", "x.txt", "text/plain", bytes.NewReader([]byte("ok")), policy, f.ident(t, f.owner, f.wsA))
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	em := &manifest.EmailStep{Attachments: []manifest.EmailAttachment{{File: "doc"}}}
	_, err = f.s.buildEmailAttachments(ctx, tx, rt, em, map[string]*manifest.Arg{"doc": {Type: "file"}}, map[string]any{"doc": upID}, nil, f.ident(t, f.owner, f.wsA))
	must(t, err)
	var consumed *string
	must(t, tx.QueryRow(ctx, `select consumed_at::text from flutics.app_uploads where id=$1`, upID).Scan(&consumed))
	if consumed == nil {
		t.Fatal("expected consumed_at set inside enqueue tx")
	}
	must(t, tx.Commit(ctx))
}

func TestEmailAttachmentDispatchE2E(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.s.Limiter.Disabled = true
	srv := &smtptest.Server{TLSMode: "starttls"}
	must(t, srv.Start())
	defer srv.Close()
	host, port := smtptest.HostPort(srv.Addr)
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": host, "port": float64(port), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)

	pr, err := f.publish(t, f.wsA, f.owner, fileMailApp)
	must(t, err)
	policy, err := f.s.UploadPolicyFor(ctx, pr.App.ID, "send", "doc", f.ident(t, f.owner, f.wsA))
	must(t, err)
	payload := []byte("ATTACH-BODY-XYZ")
	upID, err := f.s.StageUpload(ctx, pr.App.ID, "send", "doc", "x.txt", "text/plain", bytes.NewReader(payload), policy, f.ident(t, f.owner, f.wsA))
	must(t, err)

	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	em := &manifest.EmailStep{
		Attachments: []manifest.EmailAttachment{{File: "doc", Filename: "safe\r\nname.txt"}},
	}
	args := map[string]any{"doc": upID}
	attJSON, err := f.s.buildEmailAttachments(ctx, tx, rt, em, map[string]*manifest.Arg{"doc": {Type: "file"}}, args, map[string]string{}, f.ident(t, f.owner, f.wsA))
	must(t, err)
	must(t, tx.Commit(ctx))

	_, err = f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, attachments, message_id)
		values ($1,'file-mail','att-e2e','notify@example.com', ARRAY['to@example.com'], 'subj','body',$2,'<m@x>')`, f.wsA.ID, attJSON)
	must(t, err)

	sender := &email.SMTP{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return net.Dial(network, address)
	}, InsecureSkipVerify: true}
	f.s.runEmailBatch(ctx, "node-a", sender)
	if srv.MessageCount() != 1 {
		t.Fatalf("messages=%d", srv.MessageCount())
	}
	raw := string(srv.Messages[0])
	if !strings.Contains(raw, base64.StdEncoding.EncodeToString(payload)) {
		t.Fatal("attachment payload missing from SMTP DATA")
	}
	if strings.Contains(raw, "safe\r\nname") || strings.Contains(raw, "safe\rname") {
		t.Fatal("CRLF must not appear in attachment filename header")
	}
	if !strings.Contains(raw, "safe name.txt") && !strings.Contains(raw, "safe%20name.txt") && !strings.Contains(raw, "filename=\"safe") {
		t.Fatalf("expected CRLF-safe filename in message")
	}
}

func TestEmailAttachmentTooLargeNotConsumed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, fileMailApp)
	must(t, err)
	prB, err := f.publish(t, f.wsB, f.owner, strings.Replace(fileMailApp, "file-mail", "file-mail-b", 1))
	must(t, err)
	policy, err := f.s.UploadPolicyFor(ctx, pr.App.ID, "send", "doc", f.ident(t, f.owner, f.wsA))
	must(t, err)
	upID, err := f.s.StageUpload(ctx, pr.App.ID, "send", "doc", "big.bin", "text/plain", bytes.NewReader([]byte("x")), policy, f.ident(t, f.owner, f.wsA))
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.app_uploads set byte_size = $2 where id = $1`, upID, int64(11*1024*1024))
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	em := &manifest.EmailStep{Attachments: []manifest.EmailAttachment{{File: "doc"}}}
	tx, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = f.s.buildEmailAttachments(ctx, tx, rt, em, map[string]*manifest.Arg{"doc": {Type: "file"}}, map[string]any{"doc": upID}, nil, f.ident(t, f.owner, f.wsA))
	_ = tx.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "10 MiB") {
		t.Fatalf("expected size limit error, got %v", err)
	}
	var consumed *string
	must(t, f.s.DB.QueryRow(ctx, `select consumed_at::text from flutics.app_uploads where id=$1`, upID).Scan(&consumed))
	if consumed != nil {
		t.Fatal("upload must not be consumed when attachment enqueue fails")
	}
	// Wrong workspace app
	rtB, err := f.s.runtimeFor(ctx, prB.App.ID)
	must(t, err)
	txB, err := f.s.DB.Begin(ctx)
	must(t, err)
	_, err = f.s.buildEmailAttachments(ctx, txB, rtB, em, map[string]*manifest.Arg{"doc": {Type: "file"}}, map[string]any{"doc": upID}, nil, f.ident(t, f.owner, f.wsB))
	_ = txB.Rollback(ctx)
	if err == nil {
		t.Fatal("expected reject when upload belongs to another app")
	}
}

func TestEmailPerRowRecipientsAndIdempotency(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, perRowMailApp)
	must(t, err)
	_, err = f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{
		Enabled: true, UseInstanceSMTP: true, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{},
	}, f.owner.ID)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	tx, err := f.s.beginSession(ctx, rt, f.ident(t, f.owner, f.wsA), false, 30*time.Second)
	must(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `insert into `+manifest.QuoteIdent(rt.Schema)+`.targets(email, label) values ('a@example.com','Alpha'), ('b@example.com','Beta')`)
	must(t, err)

	a := rt.M.Actions[0]
	em := a.AfterCommit[0].Email
	batches, err := f.s.resolveEmailRecipients(ctx, tx, rt, a, em, nil, nil, emailVals(rt, f.ident(t, f.owner, f.wsA), nil, nil))
	must(t, err)
	if len(batches) != 2 {
		t.Fatalf("batches=%d", len(batches))
	}
	must(t, withServerRole(tx, func() error {
		_, err := f.s.enqueueAfterCommitEmails(ctx, tx, rt, a, nil, nil, nil, nil, f.ident(t, f.owner, f.wsA), "corr-1")
		return err
	}))
	must(t, tx.Commit(ctx))
	rows, err := f.s.DB.Query(ctx, `select idempotency_key, subject from flutics.email_outbox where workspace_id=$1 order by subject`, f.wsA.ID)
	must(t, err)
	defer rows.Close()
	var keys []string
	var subs []string
	for rows.Next() {
		var k, sub string
		must(t, rows.Scan(&k, &sub))
		keys = append(keys, k)
		subs = append(subs, sub)
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("distinct idempotency keys required, got %v", keys)
	}
	if !strings.Contains(subs[0]+subs[1], "Alpha") || !strings.Contains(subs[0]+subs[1], "Beta") {
		t.Fatalf("row labels in subject: %v", subs)
	}
}

func TestEmailToQueryInvalidAddressRejected(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, perRowMailApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, pr.App.ID)
	must(t, err)
	tx, err := f.s.beginSession(ctx, rt, f.ident(t, f.owner, f.wsA), false, 30*time.Second)
	must(t, err)
	_, err = tx.Exec(ctx, `insert into `+manifest.QuoteIdent(rt.Schema)+`.targets(email, label) values ('not-an-email','Bad')`)
	must(t, err)
	must(t, tx.Commit(ctx))
	a := rt.M.Actions[0]
	em := a.AfterCommit[0].Email
	qtx, err := f.s.beginSession(ctx, rt, f.ident(t, f.owner, f.wsA), true, 30*time.Second)
	must(t, err)
	_, err = f.s.resolveEmailRecipients(ctx, qtx, rt, a, em, nil, nil, emailVals(rt, f.ident(t, f.owner, f.wsA), nil, nil))
	_ = qtx.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "invalid email") {
		t.Fatalf("expected invalid email, got %v", err)
	}
}
