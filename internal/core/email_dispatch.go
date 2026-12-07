package core

import (
	"context"
	"encoding/json"
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/email"
)

var emailBackoff = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour,
}

// emailSender is SMTP plus the HTTP provider; both dial through emailDialer, so
// the egress allowlist and private-address checks cover either.
func (s *Service) emailSender() email.Sender {
	return &email.Router{
		SMTP: &email.SMTP{Dial: s.emailDialer},
		API:  &email.Mailgun{Client: &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{DialContext: s.emailDialer, DisableKeepAlives: true}}},
	}
}

// StartEmailDispatcher runs the email outbox worker until ctx is canceled.
func (s *Service) StartEmailDispatcher(ctx context.Context, nodeID string, wake <-chan struct{}) {
	sender := s.emailSender()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
		s.runEmailBatch(ctx, nodeID, sender)
	}
}

func (s *Service) runEmailBatch(ctx context.Context, nodeID string, sender email.Sender) {
	for {
		if ctx.Err() != nil {
			return
		}
		ids := s.claimEmailOutbox(ctx, nodeID)
		if len(ids) == 0 {
			return
		}
		for _, id := range ids {
			s.deliverEmail(ctx, id, nodeID, sender)
		}
	}
}

func (s *Service) claimEmailOutbox(ctx context.Context, nodeID string) []string {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil
	}
	rows, err := tx.Query(ctx, `update flutics.email_outbox o set status = 'sending', locked_until = now() + interval '5 minutes',
		locked_by = $1, attempts = attempts + 1, next_attempt_at = now() + interval '5 minutes'
		where id in (
			select id from flutics.email_outbox
			where (status = 'queued' or (status = 'sending' and locked_until < now()))
				and next_attempt_at <= now()
			order by next_attempt_at
			for update skip locked
			limit 1
		) returning o.id`, nodeID)
	if err != nil {
		tx.Rollback(ctx)
		return nil
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return nil
	}
	return ids
}

func (s *Service) deliverEmail(ctx context.Context, outboxID, nodeID string, sender email.Sender) {
	var wsID, appSlug, subj, textBody, htmlBody, from, replyTo, messageID string
	var to, cc, bcc []string
	var attJSON []byte
	var attempts int
	err := s.DB.QueryRow(ctx, `select workspace_id, app_slug, subject, coalesce(text_body,''), coalesce(html_body,''), from_addr, coalesce(reply_to,''),
		to_addrs, cc_addrs, bcc_addrs, message_id, attachments, attempts from flutics.email_outbox where id = $1`, outboxID).
		Scan(&wsID, &appSlug, &subj, &textBody, &htmlBody, &from, &replyTo, &to, &cc, &bcc, &messageID, &attJSON, &attempts)
	if err != nil {
		return
	}
	perMin := s.emailMaxPerMinute(ctx, wsID)
	if !s.Limiter.Allow(ctx, "email:"+wsID, perMin, time.Minute) {
		_, _ = s.DB.Exec(ctx, `update flutics.email_outbox set status='queued', next_attempt_at=now()+interval '20 seconds',
			attempts = greatest(attempts-1,0), locked_until=null where id=$1`, outboxID)
		return
	}
	env, err := s.resolveSMTPEnvelope(ctx, wsID)
	if err != nil {
		s.failEmail(ctx, outboxID, nodeID, wsID, appSlug, err.Error())
		return
	}
	env.From = from
	env.To = append(append(to, cc...), bcc...)
	attachments, err := s.loadEmailAttachments(ctx, attJSON)
	if err != nil {
		s.failEmail(ctx, outboxID, nodeID, wsID, appSlug, err.Error())
		return
	}
	msg := email.Message{From: from, ReplyTo: replyTo, To: to, Cc: cc, Bcc: bcc, Subject: subj, Text: textBody, HTML: htmlBody, MessageID: messageID, App: appSlug, Attachments: attachments}
	// {{secret:name}} is resolved here, at send time, so the outbox row and the
	// delivery log never hold a secret value. Branding is added afterwards so
	// instance settings are literal text, never executable template syntax.
	if err := s.resolveEmailSecrets(ctx, wsID, appSlug, &msg); err != nil {
		s.failEmail(ctx, outboxID, nodeID, wsID, appSlug, err.Error())
		return
	}
	inst, _ := s.GetInstanceBranding(ctx)
	msg.Text, msg.HTML = wrapEmailBranding(s.Cfg.PublicURL, inst, msg.Text, msg.HTML)
	raw, err := email.Build(msg)
	if err != nil {
		s.failEmail(ctx, outboxID, nodeID, wsID, appSlug, err.Error())
		return
	}
	resp, err := sender.Send(emailDialContext(ctx, wsID), env, raw)
	if err != nil {
		permanent := false
		switch err.(type) {
		case *email.PermanentError:
			permanent = true
		}
		if permanent || attempts >= 7 {
			s.failEmail(ctx, outboxID, nodeID, wsID, appSlug, err.Error())
			return
		}
		delay := emailBackoff[min(attempts-1, len(emailBackoff)-1)]
		_, _ = s.DB.Exec(ctx, `update flutics.email_outbox set status='queued', next_attempt_at=now()+$2::interval, locked_until=null, last_error=$3
			where id=$1 and status='sending' and locked_by=$4`, outboxID, delay.String(), err.Error(), nodeID)
		return
	}
	tag, _ := s.DB.Exec(ctx, `update flutics.email_outbox set status='sent', sent_at=now(), smtp_response=$2, locked_until=null
		where id=$1 and status='sending' and locked_by=$3`, outboxID, resp, nodeID)
	if tag.RowsAffected() == 0 {
		return
	}
	s.Audit(ctx, wsID, "", "system", "email.sent", outboxID, map[string]any{"app": appSlug, "recipients": len(to)})
}

func (s *Service) failEmail(ctx context.Context, id, nodeID, wsID, appSlug, msg string) {
	tag, _ := s.DB.Exec(ctx, `update flutics.email_outbox set status='failed', last_error=$2, locked_until=null
		where id=$1 and status='sending' and locked_by=$3`, id, msg, nodeID)
	if tag.RowsAffected() > 0 {
		s.Audit(ctx, wsID, "", "system", "email.failed", id, map[string]any{"app": appSlug})
	}
}

func (s *Service) emailMaxPerMinute(ctx context.Context, wsID string) int {
	n := 60
	_ = s.DB.QueryRow(ctx, `select max_per_minute from flutics.workspace_email_settings where workspace_id = $1`, wsID).Scan(&n)
	if n <= 0 {
		n = 60
	}
	return n
}

func (s *Service) resolveSMTPEnvelope(ctx context.Context, wsID string) (email.Envelope, error) {
	var enabled, useInst bool
	var wsSMTP []byte
	var wsFrom string
	err := s.DB.QueryRow(ctx, `select enabled, use_instance_smtp, smtp, from_address from flutics.workspace_email_settings where workspace_id = $1`,
		wsID).Scan(&enabled, &useInst, &wsSMTP, &wsFrom)
	if noRows(err) {
		enabled = true
		useInst = true
	} else if err != nil {
		return email.Envelope{}, err
	}
	if !enabled {
		return email.Envelope{}, errf(503, "workspace email is disabled")
	}
	cfg, _, _, err := s.loadInstanceEmailConfig(ctx)
	if err != nil {
		return email.Envelope{}, err
	}
	workspaceSMTP := !useInst && len(wsSMTP) > 0
	if workspaceSMTP {
		var sm map[string]any
		if json.Unmarshal(wsSMTP, &sm) == nil {
			cfg = map[string]any{"smtp": sm}
			if wsFrom != "" {
				cfg["from_address"] = wsFrom
			}
		}
	}
	env, err := s.smtpFromConfig(ctx, wsID, cfg, !workspaceSMTP)
	if err != nil {
		return env, err
	}
	if env.From == "" {
		if wsFrom != "" {
			env.From = wsFrom
		} else if v, _ := cfg["from_address"].(string); v != "" {
			env.From = v
		}
	}
	return env, nil
}

// EmailMaintenanceJob reclaims expired email leases.
func (s *Service) EmailMaintenanceJob(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `update flutics.email_outbox set status='queued', locked_until=null, locked_by=null
		where status='sending' and locked_until < now()`)
	if err != nil {
		return err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanEmail, "")
	return nil
}

var emailWakeMu sync.Mutex
var emailWakeCh chan struct{}

type emailDialWorkspaceKey struct{}

func emailDialContext(ctx context.Context, wsID string) context.Context {
	return context.WithValue(ctx, emailDialWorkspaceKey{}, wsID)
}

// EmailWake returns a channel notified on new email outbox rows.
func (s *Service) EmailWake() chan struct{} {
	emailWakeMu.Lock()
	defer emailWakeMu.Unlock()
	if emailWakeCh == nil {
		emailWakeCh = make(chan struct{}, 1)
	}
	return emailWakeCh
}

func (s *Service) emailDialer(ctx context.Context, network, address string) (net.Conn, error) {
	wsID, _ := ctx.Value(emailDialWorkspaceKey{}).(string)
	patterns, err := s.effectiveOutboundEgressPatterns(ctx, wsID)
	if err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if len(patterns) > 0 && !allowMatch(patterns, &url.URL{Host: host}) {
		return nil, errf(403, "email host %s is not in the egress allowlist", host)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	addrs := make([]net.IP, len(ips))
	for i, ia := range ips {
		addrs[i] = ia.IP
	}
	dialPatterns, err := s.dialPermitPatterns(ctx)
	if err != nil {
		return nil, err
	}
	ip, err := chooseDialIP(addrs, dialPatterns)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
}

type emailAttMeta struct {
	UploadID    string `json:"upload_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	ByteSize    int64  `json:"byte_size"`
}

func (s *Service) loadEmailAttachments(ctx context.Context, raw []byte) ([]email.Attachment, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var metas []emailAttMeta
	if err := json.Unmarshal(raw, &metas); err != nil {
		return nil, err
	}
	out := make([]email.Attachment, 0, len(metas))
	for _, m := range metas {
		data, ct, err := s.readUploadBytes(ctx, m.UploadID)
		if err != nil {
			return nil, err
		}
		if m.ContentType != "" {
			ct = m.ContentType
		}
		out = append(out, email.Attachment{Filename: m.Filename, ContentType: ct, Data: data})
	}
	return out, nil
}

func (s *Service) readUploadBytes(ctx context.Context, uploadID string) ([]byte, string, error) {
	var key, ct string
	err := s.DB.QueryRow(ctx, `select coalesce(storage_key,''), content_type from flutics.app_uploads where id = $1 and expires_at > now()`, uploadID).Scan(&key, &ct)
	if noRows(err) {
		return nil, "", errf(404, "attachment upload not found")
	}
	if err != nil {
		return nil, "", err
	}
	if key != "" {
		b, err := s.Store.Get(ctx, key)
		return b, ct, err
	}
	b, err := readUploadChunks(ctx, s.DB, uploadID)
	return b, ct, err
}

func emailBrandingLogoURL(publicURL string, inst InstanceBranding) string {
	if u := strings.TrimSpace(inst.LogoURL); u != "" {
		return u
	}
	if inst.LogoKey == "" {
		return ""
	}
	base := strings.TrimRight(publicURL, "/")
	if base == "" {
		return ""
	}
	return base + "/api/v1/public/branding/logo"
}

func wrapEmailBranding(publicURL string, inst InstanceBranding, text, htmlBody string) (string, string) {
	company := html.EscapeString(inst.DisplayCompany())
	if strings.TrimSpace(text) != "" && !strings.Contains(text, "— "+inst.DisplayCompany()) {
		text = strings.TrimSpace(text) + "\n\n— " + inst.DisplayCompany()
	}
	if strings.TrimSpace(htmlBody) == "" {
		return text, htmlBody
	}
	lower := strings.ToLower(htmlBody)
	if strings.Contains(lower, "<html") || strings.Contains(lower, "<body") {
		return text, htmlBody
	}
	logo := emailBrandingLogoURL(publicURL, inst)
	header := ""
	if logo != "" {
		header = `<p style="margin:0 0 12px"><img src="` + html.EscapeString(logo) + `" alt="" height="32" style="max-height:32px"></p>`
	}
	footer := `<p style="margin:16px 0 0;color:#666;font-size:12px">` + company + `</p>`
	return text, header + htmlBody + footer
}
