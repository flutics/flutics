package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const emailAuditBaseApp = `
manifest: 1
name: Mail Audit
slug: mail-audit
actions:
  - id: send
    kind: transaction
    args:
      to: { type: text, required: true }
      subj: { type: text, required: true }
      body: { type: text, required: true }
    after_commit:
      - email:
          to: ["{{args.to}}"]
          subject: "{{args.subj}}"
          text: "{{args.body}}"
`

const emailAuditReplyApp = `
manifest: 1
name: Mail Audit Reply
slug: mail-audit-reply
actions:
  - id: send
    kind: transaction
    args:
      to: { type: text, required: true }
      reply: { type: text, required: true }
    after_commit:
      - email:
          to: ["{{args.to}}"]
          subject: "Hi"
          text: "x"
          reply_to: "{{args.reply}}"
`

const scheduleEmailApp = `
manifest: 1
name: Sched Mail
slug: sched-mail
actions:
  - id: send_scheduled
    kind: transaction
    args:
      to: { type: text, required: true }
    after_commit:
      - email:
          to: ["{{args.to}}"]
          subject: "Scheduled"
          text: "from schedule"
schedules:
  - name: mail_job
    every: 1m
    groups: [finance]
    action: send_scheduled
    args: { to: "sched@example.com" }
`

func configureEmailForTests(t *testing.T, f *fixture) {
	t.Helper()
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "smtp.example.test", "port": float64(587), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	_, err = f.s.SaveWorkspaceEmailSettings(ctx, f.wsA.ID, WorkspaceEmailView{Enabled: true, UseInstanceSMTP: true, MaxPerMinute: 60, MaxPerDay: 2000, AllowedFrom: []string{}}, f.owner.ID)
	must(t, err)
}

func latestAppEmailSendAudit(t *testing.T, f *fixture) (rowOutcome, actorName string, details map[string]any, httpStatus *int) {
	t.Helper()
	var raw []byte
	err := f.s.DB.QueryRow(ctx, `select outcome, coalesce(details->>'actor_name',''), details, http_status
		from flutics.audit_events where action = 'app.email_send' and workspace_id = $1 order by id desc limit 1`, f.wsA.ID).
		Scan(&rowOutcome, &actorName, &raw, &httpStatus)
	must(t, err)
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return rowOutcome, actorName, details, httpStatus
}

func TestEmailSendAuditHappyPath(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	pr, err := f.publish(t, f.wsA, f.owner, emailAuditBaseApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{
		"to": "bob@example.com", "subj": "Hi", "body": "Hello",
	}, alice, nil); err != nil {
		t.Fatal(err)
	}
	rowOutcome, _, details, httpStatus := latestAppEmailSendAudit(t, f)
	if rowOutcome != "ok" || httpStatus != nil {
		t.Fatalf("audit row outcome=%q http=%v", rowOutcome, httpStatus)
	}
	if details["outcome"] != "queued" || details["recipients"] != float64(1) {
		t.Fatalf("meta: %+v", details)
	}
	addrs, _ := details["addresses"].([]any)
	if len(addrs) != 1 || addrs[0] != "bob@example.com" {
		t.Fatalf("addresses: %+v", details["addresses"])
	}
	raw, _ := json.Marshal(details)
	if strings.Contains(string(raw), "Hello") {
		t.Fatalf("audit must not include body: %s", raw)
	}
}

func TestEmailSendAuditSubjectCRLFDenied(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	pr, err := f.publish(t, f.wsA, f.owner, emailAuditBaseApp)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{
		"to": "bob@example.com", "subj": "bad\r\ninject", "body": "x",
	}, f.ident(t, f.alice, f.wsA), nil)
	if status(err) != 400 {
		t.Fatalf("status: %v", err)
	}
	rowOutcome, _, details, httpSt := latestAppEmailSendAudit(t, f)
	if rowOutcome != "denied" || httpSt == nil || *httpSt != 400 || details["outcome"] != "denied" {
		t.Fatalf("audit: outcome=%q http=%v meta=%+v", rowOutcome, httpSt, details)
	}
}

func TestEmailSendAuditInvalidReplyTo(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	pr, err := f.publish(t, f.wsA, f.owner, emailAuditReplyApp)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{
		"to": "bob@example.com", "reply": "not-an-email",
	}, f.ident(t, f.alice, f.wsA), nil)
	if status(err) != 400 {
		t.Fatalf("status: %v", err)
	}
	rowOutcome, _, details, _ := latestAppEmailSendAudit(t, f)
	if rowOutcome != "denied" || details["outcome"] != "denied" {
		t.Fatalf("audit: %+v", details)
	}
}

func TestEmailSendAuditOversizedBody(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	big := strings.Repeat("x", emailMaxBodyBytes+1)
	man := `
manifest: 1
name: Mail Audit Big
slug: mail-audit-big
actions:
  - id: send
    kind: transaction
    args:
      to: { type: text, required: true }
    after_commit:
      - email:
          to: ["{{args.to}}"]
          subject: "Hi"
          text: "` + big + `"
`
	pr, err := f.publish(t, f.wsA, f.owner, man)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{"to": "bob@example.com"}, f.ident(t, f.alice, f.wsA), nil)
	if status(err) != 400 {
		t.Fatalf("status: %v", err)
	}
	_, _, details, _ := latestAppEmailSendAudit(t, f)
	if details["outcome"] != "denied" {
		t.Fatalf("meta: %+v", details)
	}
}

func TestEmailSendAuditDailyQuotaRateLimited(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	_, err := f.s.DB.Exec(ctx, `update flutics.workspace_email_settings set max_per_day = 1 where workspace_id = $1`, f.wsA.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.email_outbox(workspace_id, app_slug, idempotency_key, from_addr, to_addrs, subject, text_body, message_id, created_at)
		values ($1,'x','seed','notify@example.com',array['a@example.com'],'s','t','<s@flutics>', now())`, f.wsA.ID)
	must(t, err)
	pr, err := f.publish(t, f.wsA, f.owner, emailAuditBaseApp)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{
		"to": "bob@example.com", "subj": "Hi", "body": "x",
	}, f.ident(t, f.alice, f.wsA), nil)
	if status(err) != 429 {
		t.Fatalf("status: %v", err)
	}
	_, _, details, httpSt := latestAppEmailSendAudit(t, f)
	if details["outcome"] != "rate_limited" || httpSt == nil || *httpSt != 429 {
		t.Fatalf("audit: http=%v meta=%+v", httpSt, details)
	}
}

func TestEmailSendAuditUnconfigured(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, emailAuditBaseApp)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "send", map[string]any{
		"to": "bob@example.com", "subj": "Hi", "body": "x",
	}, f.ident(t, f.alice, f.wsA), nil)
	if e, ok := AsError(err); !ok || e.Status != 503 || e.Msg != errEmailFromNotConfigured.Msg {
		t.Fatalf("err: %v", err)
	}
	_, _, details, httpSt := latestAppEmailSendAudit(t, f)
	if details["outcome"] != "unconfigured" || httpSt == nil || *httpSt != 503 {
		t.Fatalf("audit: http=%v meta=%+v", httpSt, details)
	}
}

func TestEmailSendAuditScheduleSystemActor(t *testing.T) {
	f := setup(t)
	configureEmailForTests(t, f)
	_, err := f.publish(t, f.wsA, f.owner, scheduleEmailApp)
	must(t, err)
	must(t, f.s.runSchedules(ctx, time.Now().UTC().Add(2*time.Hour)))
	_, actorName, details, _ := latestAppEmailSendAudit(t, f)
	if actorName != "system" || details["outcome"] != "queued" {
		t.Fatalf("actor=%q meta=%+v", actorName, details)
	}
}
