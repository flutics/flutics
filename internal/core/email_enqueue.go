package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/cluster"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func (s *Service) enqueueAfterCommitEmails(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, argMap map[string]*manifest.Arg, args map[string]any, binds, stepVars map[string]string, id *Identity, correlationID string) error {
	if len(a.AfterCommit) == 0 {
		return nil
	}
	vals := emailVals(rt, id, binds, stepVars)
	templates := map[string]*manifest.EmailTemplate{}
	for _, t := range rt.M.EmailTemplates {
		if t != nil {
			templates[t.ID] = t
		}
	}
	var count int
	for i, step := range a.AfterCommit {
		if step.Email == nil {
			continue
		}
		em := step.Email
		subj, text, htmlBody, err := resolveEmailContent(em, templates, vals, rt.M)
		if err != nil {
			return err
		}
		recipients, err := s.resolveEmailRecipients(ctx, tx, rt, a, em, argMap, binds, vals)
		if err != nil {
			return err
		}
		for _, batch := range recipients {
			idem := em.IdempotencyKey
			if idem == "" {
				h := sha256.Sum256([]byte(strings.Join(batch.To, ",")))
				idem = fmt.Sprintf("%s:%d:%s", correlationID, i, hex.EncodeToString(h[:8]))
			} else {
				idem = renderEmailTemplate(idem, vals, false)
			}
			from := strings.TrimSpace(em.From)
			if from == "" {
				from, err = s.defaultFromAddress(ctx, rt.WorkspaceID)
				if err != nil {
					return err
				}
			}
			if err := s.checkEmailFrom(ctx, rt.WorkspaceID, from); err != nil {
				return err
			}
			if err := s.checkEmailDailyQuota(ctx, tx, rt.WorkspaceID); err != nil {
				return err
			}
			msgID := fmt.Sprintf("<%s@meadow>", events.NewID())
			attJSON, err := s.buildEmailAttachments(ctx, tx, rt, em, argMap, args, vals, id)
			if err != nil {
				return err
			}
			replyTo := renderEmailTemplate(em.ReplyTo, vals, false)
			var outID string
			err = tx.QueryRow(ctx, `insert into meadow.email_outbox(
				workspace_id, app_id, app_slug, action_id, step, correlation_id, idempotency_key,
				from_addr, reply_to, to_addrs, cc_addrs, bcc_addrs, subject, text_body, html_body, attachments, message_id, created_by)
				values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
				on conflict (workspace_id, idempotency_key) do nothing
				returning id`, rt.WorkspaceID, rt.AppID, rt.Slug, a.ID, i, correlationID, idem,
				from, nullStr(replyTo), batch.To, batch.Cc, batch.Bcc, subj, text, htmlBody, attJSON, msgID, id.UserID).Scan(&outID)
			if err != nil && !noRows(err) {
				return err
			}
			if outID != "" {
				count++
			}
		}
	}
	if count > 0 {
		cluster.Notify(ctx, tx, cluster.ChanEmail, "")
		_, _ = s.emitTx(ctx, tx, rt.WorkspaceID, rt.AppID, rt.Slug, "email.queued", events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"},
			map[string]any{"count": count, "app": rt.Slug, "action": a.ID})
	}
	return nil
}

type emailRecipientBatch struct {
	To, Cc, Bcc []string
}

func emailVals(rt *appRuntime, id *Identity, binds, stepVars map[string]string) map[string]string {
	vals := webhookVals(rt, "", id, binds, stepVars)
	vals["now"] = time.Now().UTC().Format(time.RFC3339)
	vals["today"] = time.Now().UTC().Format("2006-01-02")
	return vals
}

func resolveEmailContent(em *manifest.EmailStep, templates map[string]*manifest.EmailTemplate, vals map[string]string, m *manifest.Manifest) (subj, text, htmlBody string, err error) {
	if em.Template != "" {
		t := templates[em.Template]
		if t == nil {
			return "", "", "", errf(500, "unknown email template %q", em.Template)
		}
		subj, text, htmlBody = t.Subject, t.Text, t.HTML
	} else {
		subj, text, htmlBody = em.Subject, em.Text, em.HTML
	}
	subj = renderEmailTemplate(subj, vals, false)
	text = renderEmailTemplate(text, vals, false)
	htmlBody = renderEmailTemplate(htmlBody, vals, true)
	if strings.TrimSpace(subj) == "" || (text == "" && htmlBody == "") {
		return "", "", "", errf(500, "email step needs subject and body")
	}
	return subj, text, htmlBody, nil
}

func renderEmailTemplate(s string, vals map[string]string, escapeHTML bool) string {
	return tmplRe.ReplaceAllStringFunc(s, func(m string) string {
		k := tmplRe.FindStringSubmatch(m)[1]
		if strings.HasPrefix(k, "secret:") {
			return m
		}
		v, ok := vals[k]
		if strings.HasPrefix(k, "row.") {
			ok = true
		}
		if !ok {
			return m
		}
		if escapeHTML {
			return html.EscapeString(v)
		}
		return v
	})
}

func (s *Service) resolveEmailRecipients(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, em *manifest.EmailStep, argMap map[string]*manifest.Arg, binds, vals map[string]string) ([]emailRecipientBatch, error) {
	anon := a.AllowAnonymous || a.AllowExternal || rt.M.Access.Public || rt.M.Access.External
	var batches []emailRecipientBatch
	addrs := func(list []string) ([]string, error) {
		out := []string{}
		seen := map[string]bool{}
		for _, raw := range list {
			rendered := renderEmailTemplate(raw, vals, false)
			for _, part := range strings.Split(rendered, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				if anon && strings.HasPrefix(raw, "{{args.") {
					return nil, errf(400, "anonymous or external actions cannot use args for email recipients")
				}
				addr, err := mail.ParseAddress(part)
				if err != nil {
					return nil, errf(400, "invalid email address %q", part)
				}
				e := strings.ToLower(addr.Address)
				if !seen[e] {
					seen[e] = true
					out = append(out, e)
				}
				if len(out) > 50 {
					return nil, errf(400, "too many recipients")
				}
			}
		}
		return out, nil
	}
	to, err := addrs(em.To)
	if err != nil {
		return nil, err
	}
	cc, _ := addrs(em.Cc)
	bcc, _ := addrs(em.Bcc)
	if em.ToQuery != "" {
		q := findQuery(rt.M, em.ToQuery)
		if q == nil || q.Connection != "" {
			return nil, errf(400, "to_query must name a postgres query")
		}
		rows, err := s.runEmailQuery(ctx, tx, rt, q, binds)
		if err != nil {
			return nil, err
		}
		if len(rows) > 500 {
			return nil, errf(400, "to_query returned too many rows")
		}
		for _, row := range rows {
			emailCol, ok := row["email"]
			if !ok {
				return nil, errf(400, "to_query must return an email column")
			}
			rowVals := map[string]string{}
			for k, v := range vals {
				rowVals[k] = v
			}
			for k, v := range row {
				rowVals["row."+k] = v
			}
			if em.PerRow {
				batches = append(batches, emailRecipientBatch{To: []string{emailCol}, Cc: cc, Bcc: bcc})
			} else {
				to = append(to, emailCol)
			}
		}
	}
	if len(to) == 0 && len(batches) == 0 {
		return nil, errf(400, "email step needs recipients")
	}
	if len(batches) == 0 {
		batches = append(batches, emailRecipientBatch{To: to, Cc: cc, Bcc: bcc})
	}
	return batches, nil
}

func findQuery(m *manifest.Manifest, id string) *manifest.Query {
	for _, q := range m.Queries {
		if q != nil && q.ID == id {
			return q
		}
	}
	return nil
}

func (s *Service) runEmailQuery(ctx context.Context, tx pgx.Tx, rt *appRuntime, q *manifest.Query, binds map[string]string) ([]map[string]string, error) {
	if err := s.setSessionRole(ctx, tx, rt); err != nil {
		return nil, err
	}
	defer tx.Exec(ctx, "reset role")
	// ponytail: minimal row scan for email column only
	sql := q.SQL
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	desc := rows.FieldDescriptions()
	out := []map[string]string{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := map[string]string{}
		for i, fd := range desc {
			if vals[i] != nil {
				row[string(fd.Name)] = fmt.Sprint(vals[i])
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Service) checkEmailDailyQuota(ctx context.Context, tx pgx.Tx, wsID string) error {
	maxDay := 2000
	var n int
	_ = s.DB.QueryRow(ctx, `select max_per_day from meadow.workspace_email_settings where workspace_id = $1`, wsID).Scan(&maxDay)
	err := tx.QueryRow(ctx, `select count(*) from meadow.email_outbox where workspace_id = $1 and created_at >= date_trunc('day', now())`, wsID).Scan(&n)
	if err != nil {
		return err
	}
	if n >= maxDay {
		return errf(429, "email_quota_exceeded")
	}
	return nil
}

func (s *Service) defaultFromAddress(ctx context.Context, wsID string) (string, error) {
	var from string
	err := s.DB.QueryRow(ctx, `select from_address from meadow.workspace_email_settings where workspace_id = $1`, wsID).Scan(&from)
	if err == nil && from != "" {
		return from, nil
	}
	var cfg []byte
	_ = s.DB.QueryRow(ctx, `select config from meadow.instance_settings where key = 'email'`).Scan(&cfg)
	var m map[string]any
	if json.Unmarshal(cfg, &m) == nil {
		if v, _ := m["from_address"].(string); v != "" {
			return v, nil
		}
	}
	return "", errf(500, "email from address is not configured")
}

func (s *Service) checkEmailFrom(ctx context.Context, wsID, from string) error {
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return errf(400, "invalid from address")
	}
	from = strings.ToLower(addr.Address)
	var allowed []string
	var configured string
	_ = s.DB.QueryRow(ctx, `select from_address, allowed_from from meadow.workspace_email_settings where workspace_id = $1`, wsID).Scan(&configured, &allowed)
	if strings.EqualFold(configured, from) {
		return nil
	}
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "@") && strings.HasSuffix(from, strings.ToLower(a)) {
			return nil
		}
		if strings.EqualFold(a, from) {
			return nil
		}
	}
	return errf(400, "from address %q is not allowed for this workspace", from)
}

func (s *Service) buildEmailAttachments(ctx context.Context, tx pgx.Tx, rt *appRuntime, em *manifest.EmailStep, argMap map[string]*manifest.Arg, args map[string]any, vals map[string]string, id *Identity) ([]byte, error) {
	type attMeta struct {
		UploadID    string `json:"upload_id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		ByteSize    int64  `json:"byte_size"`
	}
	var metas []attMeta
	var total int64
	if len(em.Attachments) > 5 {
		return nil, errf(400, "too many attachments")
	}
	for _, a := range em.Attachments {
		if len(metas) >= 5 {
			return nil, errf(400, "too many attachments")
		}
		ar := argMap[a.File]
		if ar == nil || ar.Type != "file" {
			return nil, errf(400, "attachment file arg %q not found", a.File)
		}
		rawVal := ""
		if v, ok := args[a.File]; ok && v != nil {
			rawVal = fmt.Sprint(v)
		}
		upID, err := s.ResolveFileArg(ctx, rt.AppID, ar, rawVal, id)
		if err != nil {
			return nil, err
		}
		if upID == "" {
			continue
		}
		if err := s.MarkUploadConsumed(ctx, upID); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `update meadow.app_uploads set expires_at = greatest(expires_at, now() + interval '7 days') where id = $1`, upID)
		if err != nil {
			return nil, err
		}
		fn := renderEmailTemplate(orDefault(a.Filename, a.File), vals, false)
		var ct string
		var size int64
		_ = tx.QueryRow(ctx, `select content_type, byte_size from meadow.app_uploads where id = $1`, upID).Scan(&ct, &size)
		total += size
		if total > 10*1024*1024 {
			return nil, errf(400, "attachments exceed 10 MiB")
		}
		metas = append(metas, attMeta{UploadID: upID, Filename: fn, ContentType: ct, ByteSize: size})
	}
	b, _ := json.Marshal(metas)
	return b, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
