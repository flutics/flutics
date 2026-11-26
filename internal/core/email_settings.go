package core

import (
	"context"
	"encoding/json"
	"net/mail"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/email"
	"github.com/flutics/flutics/internal/vault"
)

const SettingEmail = "email"

type WorkspaceEmailView struct {
	Enabled         bool           `json:"enabled"`
	UseInstanceSMTP bool           `json:"use_instance_smtp"`
	SMTP            map[string]any `json:"smtp"`
	FromAddress     string         `json:"from_address"`
	FromName        string         `json:"from_name"`
	AllowedFrom     []string       `json:"allowed_from"`
	MaxPerMinute    int            `json:"max_per_minute"`
	MaxPerDay       int            `json:"max_per_day"`
	UpdatedAt       *time.Time     `json:"updated_at,omitempty"`
	UpdatedBy       string         `json:"updated_by,omitempty"`
}

type EmailOutboxRow struct {
	ID            string     `json:"id"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	NextAttemptAt time.Time  `json:"next_attempt_at"`
	LastError     string     `json:"last_error,omitempty"`
	AppSlug       string     `json:"app_slug"`
	ActionID      string     `json:"action_id"`
	FromAddr      string     `json:"from_addr"`
	ToAddrs       []string   `json:"to_addrs"`
	Subject       string     `json:"subject"`
	SentAt        *time.Time `json:"sent_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

func (s *Service) loadInstanceEmailConfig(ctx context.Context) (map[string]any, *time.Time, string, error) {
	var cfg map[string]any
	var at time.Time
	var by string
	err := s.DB.QueryRow(ctx, `select i.config, i.updated_at, coalesce(u.name, '') from flutics.instance_settings i
		left join flutics.users u on u.id = i.updated_by where i.key = $1`, SettingEmail).Scan(&cfg, &at, &by)
	if noRows(err) {
		return map[string]any{}, nil, "", nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	return cfg, &at, by, nil
}

func redactSMTP(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	if smtp, _ := out["smtp"].(map[string]any); smtp != nil {
		s2 := map[string]any{}
		for k, v := range smtp {
			s2[k] = v
		}
		if ps, _ := s2["password_secret"].(string); ps != "" {
			s2["password_secret_set"] = true
			delete(s2, "password_secret")
		}
		out["smtp"] = s2
	}
	return out
}

// GetInstanceEmailSetting returns instance SMTP defaults (secrets as metadata only).
func (s *Service) GetInstanceEmailSetting(ctx context.Context) (*SettingView, error) {
	cfg, at, by, err := s.loadInstanceEmailConfig(ctx)
	if err != nil {
		return nil, err
	}
	src := "env"
	if at != nil {
		src = "settings"
	}
	return &SettingView{
		Key: SettingEmail, Config: redactSMTP(cfg), Secrets: map[string]SecretState{}, Source: src,
		UpdatedAt: at, UpdatedBy: by,
	}, nil
}

// SaveInstanceEmailSetting stores instance email configuration.
func (s *Service) SaveInstanceEmailSetting(ctx context.Context, cfg map[string]any, userID string) (*SettingView, error) {
	if cfg == nil {
		cfg = map[string]any{}
	}
	if v, ok := cfg["from_address"].(string); ok && strings.TrimSpace(v) != "" {
		if _, err := mail.ParseAddress(v); err != nil {
			return nil, errf(400, "invalid from_address")
		}
	}
	if smtp, ok := cfg["smtp"].(map[string]any); ok {
		if m, ok := smtp["max_per_minute"].(float64); ok && (m <= 0 || m > 500) {
			return nil, errf(400, "invalid smtp max_per_minute")
		}
	}
	cur, _, _, _ := s.loadInstanceEmailConfig(ctx)
	if smtp, ok := cfg["smtp"].(map[string]any); ok {
		if curSMTP, _ := cur["smtp"].(map[string]any); curSMTP != nil {
			if _, has := smtp["password_secret"]; !has {
				if ps, _ := curSMTP["password_secret"].(string); ps != "" {
					smtp["password_secret"] = ps
				}
			}
		}
	}
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_by, updated_at, org_id) values ($1,$2,$3,now(),$4)
		on conflict (key) do update set config = excluded.config, updated_by = excluded.updated_by, updated_at = now()`,
		SettingEmail, cfg, nullable(userID), oid); err != nil {
		return nil, err
	}
	cluster.Notify(ctx, s.DB, cluster.ChanSettings, SettingEmail)
	s.Audit(ctx, "", userID, "", "settings.update", SettingEmail, nil)
	return s.GetInstanceEmailSetting(ctx)
}

// TestInstanceEmail sends a one-off message using the provided or stored config.
func (s *Service) TestInstanceEmail(ctx context.Context, cfg map[string]any, to, userID string) (*TestResult, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil, errf(400, "to is required")
	}
	if cfg == nil {
		var err error
		cfg, _, _, err = s.loadInstanceEmailConfig(ctx)
		if err != nil {
			return nil, err
		}
	}
	wsID := ""
	env, err := s.smtpFromConfig(ctx, wsID, cfg, true)
	if err != nil {
		return &TestResult{OK: false, Error: err.Error()}, nil
	}
	res, err := s.sendTestEmail(ctx, env, to)
	if err == nil && res.OK {
		s.Audit(ctx, "", userID, "", "email.test", SettingEmail, map[string]any{"scope": "instance"})
	}
	return res, err
}

// TestWorkspaceEmail sends a test using stored workspace SMTP (workspace-scoped secrets only).
func (s *Service) TestWorkspaceEmail(ctx context.Context, wsID, to, userID string) (*TestResult, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil, errf(400, "to is required")
	}
	ws, err := s.GetWorkspaceEmailSettings(ctx, wsID)
	if err != nil {
		return nil, err
	}
	if !ws.Enabled {
		return &TestResult{OK: false, Error: "workspace email is disabled"}, nil
	}
	cfg := map[string]any{"from_address": ws.FromAddress}
	if ws.UseInstanceSMTP {
		inst, _, _, err := s.loadInstanceEmailConfig(ctx)
		if err != nil {
			return nil, err
		}
		if sm, ok := inst["smtp"].(map[string]any); ok {
			cfg["smtp"] = sm
		}
		if ws.FromAddress == "" {
			if v, _ := inst["from_address"].(string); v != "" {
				cfg["from_address"] = v
			}
		}
	} else {
		cfg["smtp"] = ws.SMTP
	}
	env, err := s.resolveSMTPEnvelope(ctx, wsID)
	if err != nil {
		return &TestResult{OK: false, Error: err.Error()}, nil
	}
	if env.From == "" {
		if v, _ := cfg["from_address"].(string); v != "" {
			env.From = v
		}
	}
	res, err := s.sendTestEmail(ctx, env, to)
	if err == nil && res.OK {
		s.Audit(ctx, wsID, userID, "", "email.test", wsID, map[string]any{"scope": "workspace"})
	}
	return res, err
}

func (s *Service) sendTestEmail(ctx context.Context, env email.Envelope, to string) (*TestResult, error) {
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return nil, errf(400, "invalid test recipient %q", to)
	}
	// The SMTP envelope (RCPT TO) is separate from the To: header; without it the
	// relay sees no recipients and rejects DATA ("554 5.5.1 no valid recipients").
	env.To = []string{addr.Address}
	msg := email.Message{From: env.From, To: []string{addr.Address}, Subject: "Flutics email test", Text: "This is a test message from Flutics.", MessageID: "<flutics-test@flutics>"}
	raw, err := email.Build(msg)
	if err != nil {
		return &TestResult{OK: false, Error: err.Error()}, nil
	}
	var sender email.Sender = &email.SMTP{Dial: s.emailDialer}
	if s.emailTestSender != nil {
		sender = s.emailTestSender
	}
	t0 := time.Now()
	_, err = sender.Send(ctx, env, raw)
	res := &TestResult{OK: err == nil, Ms: float64(time.Since(t0).Microseconds()) / 1000, Backend: env.Host}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}

func (s *Service) GetWorkspaceEmailSettings(ctx context.Context, wsID string) (*WorkspaceEmailView, error) {
	v := &WorkspaceEmailView{Enabled: true, UseInstanceSMTP: true, SMTP: map[string]any{}, MaxPerMinute: 60, MaxPerDay: 2000}
	var smtp []byte
	var at time.Time
	var by string
	err := s.DB.QueryRow(ctx, `select enabled, use_instance_smtp, smtp, from_address, from_name, allowed_from, max_per_minute, max_per_day, updated_at, coalesce(u.name,'')
		from flutics.workspace_email_settings w left join flutics.users u on u.id = w.updated_by where w.workspace_id = $1`, wsID).
		Scan(&v.Enabled, &v.UseInstanceSMTP, &smtp, &v.FromAddress, &v.FromName, &v.AllowedFrom, &v.MaxPerMinute, &v.MaxPerDay, &at, &by)
	if noRows(err) {
		return v, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(smtp, &v.SMTP)
	if red, ok := redactSMTP(map[string]any{"smtp": v.SMTP})["smtp"].(map[string]any); ok {
		v.SMTP = red
	}
	v.UpdatedAt = &at
	v.UpdatedBy = by
	return v, nil
}

func (s *Service) SaveWorkspaceEmailSettings(ctx context.Context, wsID string, in WorkspaceEmailView, userID string) (*WorkspaceEmailView, error) {
	if in.MaxPerMinute <= 0 || in.MaxPerMinute > 500 {
		return nil, errf(400, "max_per_minute must be between 1 and 500")
	}
	if in.MaxPerDay <= 0 || in.MaxPerDay > 50000 {
		return nil, errf(400, "max_per_day must be between 1 and 50000")
	}
	if in.FromAddress != "" {
		if _, err := mail.ParseAddress(in.FromAddress); err != nil {
			return nil, errf(400, "invalid from_address")
		}
	}
	cur, _ := s.GetWorkspaceEmailSettings(ctx, wsID)
	smtp := in.SMTP
	if smtp == nil {
		smtp = map[string]any{}
	}
	if ps, ok := smtp["password_secret"].(string); !ok || ps == "" {
		var raw []byte
		if err := s.DB.QueryRow(ctx, `select smtp from flutics.workspace_email_settings where workspace_id = $1`, wsID).Scan(&raw); err == nil {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if p, _ := m["password_secret"].(string); p != "" {
				smtp["password_secret"] = p
			}
		}
	}
	_ = cur // previous row merged into smtp when password omitted
	smtpJSON, _ := json.Marshal(smtp)
	_, err := s.DB.Exec(ctx, `insert into flutics.workspace_email_settings(workspace_id, enabled, use_instance_smtp, smtp, from_address, from_name, allowed_from, max_per_minute, max_per_day, updated_by, updated_at, org_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now(),(select w.org_id from flutics.workspaces w where w.id = $1))
		on conflict (workspace_id) do update set enabled=excluded.enabled, use_instance_smtp=excluded.use_instance_smtp, smtp=excluded.smtp,
		from_address=excluded.from_address, from_name=excluded.from_name, allowed_from=excluded.allowed_from,
		max_per_minute=excluded.max_per_minute, max_per_day=excluded.max_per_day, updated_by=excluded.updated_by, updated_at=now()`,
		wsID, in.Enabled, in.UseInstanceSMTP, smtpJSON, in.FromAddress, in.FromName, in.AllowedFrom, in.MaxPerMinute, in.MaxPerDay, nullable(userID))
	if err != nil {
		return nil, err
	}
	s.Audit(ctx, wsID, userID, "", "email.settings.update", wsID, nil)
	return s.GetWorkspaceEmailSettings(ctx, wsID)
}

func (s *Service) ListEmailOutbox(ctx context.Context, wsID string, limit int) ([]EmailOutboxRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.Query(ctx, `select id, status, attempts, next_attempt_at, coalesce(last_error,''), app_slug, action_id, from_addr, to_addrs, subject, sent_at, created_at
		from flutics.email_outbox where workspace_id = $1 order by created_at desc limit $2`, wsID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EmailOutboxRow
	for rows.Next() {
		var r EmailOutboxRow
		if err := rows.Scan(&r.ID, &r.Status, &r.Attempts, &r.NextAttemptAt, &r.LastError, &r.AppSlug, &r.ActionID, &r.FromAddr, &r.ToAddrs, &r.Subject, &r.SentAt, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) RetryEmailOutbox(ctx context.Context, wsID, id, userID string) error {
	tag, err := s.DB.Exec(ctx, `update flutics.email_outbox set status='queued', next_attempt_at=now(), locked_until=null, locked_by=null, last_error=null
		where id=$1 and workspace_id=$2 and status in ('failed','canceled')`, id, wsID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errf(404, "not found")
	}
	cluster.Notify(ctx, s.DB, cluster.ChanEmail, "")
	s.Audit(ctx, wsID, userID, "", "email.retry", id, nil)
	return nil
}

func (s *Service) CancelEmailOutbox(ctx context.Context, wsID, id, userID string) error {
	tag, err := s.DB.Exec(ctx, `update flutics.email_outbox set status='canceled', locked_until=null, locked_by=null
		where id=$1 and workspace_id=$2 and status in ('queued','sending','failed')`, id, wsID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errf(404, "not found")
	}
	s.Audit(ctx, wsID, userID, "", "email.cancel", id, nil)
	return nil
}

func (s *Service) smtpFromConfig(ctx context.Context, wsID string, cfg map[string]any, instanceOnly bool) (email.Envelope, error) {
	var env email.Envelope
	smtp, _ := cfg["smtp"].(map[string]any)
	if smtp == nil {
		return env, errf(500, "email_not_configured")
	}
	env.Host, _ = smtp["host"].(string)
	if p, ok := smtp["port"].(float64); ok {
		env.Port = int(p)
	} else if p, ok := smtp["port"].(int); ok {
		env.Port = p
	}
	env.TLSMode, _ = smtp["tls"].(string)
	if env.TLSMode == "none" || env.TLSMode == "" {
		return env, errf(400, "smtp tls must be starttls or implicit")
	}
	env.Username, _ = smtp["username"].(string)
	if ps, _ := smtp["password_secret"].(string); ps != "" {
		scope := vault.Scope{Kind: "instance"}
		if !instanceOnly {
			scope = vault.Scope{Kind: "workspace", WorkspaceID: wsID}
		}
		pw, err := s.resolvePlatformSecret(ctx, scope, ps, "email", wsID)
		if err != nil {
			return env, err
		}
		env.Password = string(pw)
	}
	env.From, _ = cfg["from_address"].(string)
	if env.Host == "" || env.Port == 0 {
		return env, errf(500, "email_not_configured")
	}
	return env, nil
}
