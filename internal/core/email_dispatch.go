package core

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/meadow-platform/meadow/internal/cluster"
	"github.com/meadow-platform/meadow/internal/email"
)

var emailBackoff = []time.Duration{
	time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour,
}

// StartEmailDispatcher runs the email outbox worker until ctx is canceled.
func (s *Service) StartEmailDispatcher(ctx context.Context, nodeID string, wake <-chan struct{}) {
	smtp := &email.SMTP{Dial: s.emailDialer}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
		s.runEmailBatch(ctx, nodeID, smtp)
	}
}

func (s *Service) runEmailBatch(ctx context.Context, nodeID string, sender email.Sender) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return
	}
	rows, err := tx.Query(ctx, `update meadow.email_outbox o set status = 'sending', locked_until = now() + interval '2 minutes',
		locked_by = $1, attempts = attempts + 1, next_attempt_at = now() + interval '2 minutes'
		where id in (
			select id from meadow.email_outbox
			where (status = 'queued' or (status = 'sending' and locked_until < now()))
				and next_attempt_at <= now()
			order by next_attempt_at
			for update skip locked
			limit 10
		) returning o.id`, nodeID)
	if err != nil {
		tx.Rollback(ctx)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return
	}
	for _, id := range ids {
		s.deliverEmail(ctx, id, sender)
	}
}

func (s *Service) deliverEmail(ctx context.Context, outboxID string, sender email.Sender) {
	var wsID, appSlug, subj, textBody, htmlBody, from, replyTo, messageID string
	var to, cc, bcc []string
	var attempts int
	err := s.DB.QueryRow(ctx, `select workspace_id, app_slug, subject, coalesce(text_body,''), coalesce(html_body,''), from_addr, coalesce(reply_to,''),
		to_addrs, cc_addrs, bcc_addrs, message_id, attempts from meadow.email_outbox where id = $1`, outboxID).
		Scan(&wsID, &appSlug, &subj, &textBody, &htmlBody, &from, &replyTo, &to, &cc, &bcc, &messageID, &attempts)
	if err != nil {
		return
	}
	perMin := s.emailMaxPerMinute(ctx, wsID)
	if !s.Limiter.Allow(ctx, "email:"+wsID, perMin, time.Minute) {
		_, _ = s.DB.Exec(ctx, `update meadow.email_outbox set status='queued', next_attempt_at=now()+interval '20 seconds',
			attempts = greatest(attempts-1,0), locked_until=null where id=$1`, outboxID)
		return
	}
	env, err := s.resolveSMTPEnvelope(ctx, wsID)
	if err != nil {
		s.failEmail(ctx, outboxID, wsID, appSlug, err.Error())
		return
	}
	env.From = from
	env.To = append(append(to, cc...), bcc...)
	msg := email.Message{From: from, ReplyTo: replyTo, To: to, Cc: cc, Bcc: bcc, Subject: subj, Text: textBody, HTML: htmlBody, MessageID: messageID, App: appSlug}
	raw, err := email.Build(msg)
	if err != nil {
		s.failEmail(ctx, outboxID, wsID, appSlug, err.Error())
		return
	}
	resp, err := sender.Send(ctx, env, raw)
	if err != nil {
		permanent := false
		switch err.(type) {
		case *email.PermanentError:
			permanent = true
		}
		if permanent || attempts >= 7 {
			s.failEmail(ctx, outboxID, wsID, appSlug, err.Error())
			return
		}
		delay := emailBackoff[min(attempts-1, len(emailBackoff)-1)]
		_, _ = s.DB.Exec(ctx, `update meadow.email_outbox set status='queued', next_attempt_at=now()+$2::interval, locked_until=null, last_error=$3 where id=$1`,
			outboxID, delay.String(), err.Error())
		return
	}
	_, _ = s.DB.Exec(ctx, `update meadow.email_outbox set status='sent', sent_at=now(), smtp_response=$2, locked_until=null where id=$1`, outboxID, resp)
	s.Audit(ctx, wsID, "", "system", "email.sent", outboxID, map[string]any{"app": appSlug, "recipients": len(to)})
}

func (s *Service) failEmail(ctx context.Context, id, wsID, appSlug, msg string) {
	_, _ = s.DB.Exec(ctx, `update meadow.email_outbox set status='failed', last_error=$2, locked_until=null where id=$1`, id, msg)
	s.Audit(ctx, wsID, "", "system", "email.failed", id, map[string]any{"app": appSlug})
}

func (s *Service) emailMaxPerMinute(ctx context.Context, wsID string) int {
	n := 60
	_ = s.DB.QueryRow(ctx, `select max_per_minute from meadow.workspace_email_settings where workspace_id = $1`, wsID).Scan(&n)
	if n <= 0 {
		n = 60
	}
	return n
}

func (s *Service) resolveSMTPEnvelope(ctx context.Context, wsID string) (email.Envelope, error) {
	useInst := true
	var wsSMTP []byte
	var wsFrom string
	err := s.DB.QueryRow(ctx, `select use_instance_smtp, smtp, from_address from meadow.workspace_email_settings where workspace_id = $1 and enabled`,
		wsID).Scan(&useInst, &wsSMTP, &wsFrom)
	if err != nil && !noRows(err) {
		return email.Envelope{}, err
	}
	cfg, _, _, err := s.loadInstanceEmailConfig(ctx)
	if err != nil {
		return email.Envelope{}, err
	}
	instanceSMTP := !useInst && len(wsSMTP) > 0
	if instanceSMTP {
		var sm map[string]any
		if json.Unmarshal(wsSMTP, &sm) == nil {
			cfg = map[string]any{"smtp": sm}
			if wsFrom != "" {
				cfg["from_address"] = wsFrom
			}
		}
	}
	env, err := s.smtpFromConfig(ctx, wsID, cfg, !instanceSMTP)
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
	_, err := s.DB.Exec(ctx, `update meadow.email_outbox set status='queued', locked_until=null, locked_by=null
		where status='sending' and locked_until < now()`)
	if err != nil {
		return err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanEmail, "")
	return nil
}

var emailWakeMu sync.Mutex
var emailWakeCh chan struct{}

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
	patterns, err := s.effectiveAllowPatterns(ctx, "", "egress")
	if err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	addrs := make([]net.IP, len(ips))
	for i, ia := range ips {
		addrs[i] = ia.IP
	}
	ip, err := chooseDialIP(addrs, patterns)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
}
