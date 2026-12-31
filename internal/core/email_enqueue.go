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
	"unicode/utf8"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/tracing"
	"github.com/jackc/pgx/v5"
)

const (
	emailMaxSubjectRunes = 200
	emailMaxBodyBytes    = 256 * 1024
)

// errEmailFromNotConfigured is returned when no instance/workspace from address exists.
var errEmailFromNotConfigured = &Error{Status: 503, Code: "email_from_unconfigured", Msg: "email from address is not configured"}

type emailSendAuditSnap struct {
	recipients int
	addresses  []string
	subject    string
}

func actionHasAfterCommitEmail(a *manifest.Action) bool {
	for _, step := range a.AfterCommit {
		if step.Email != nil {
			return true
		}
	}
	return false
}

func (s *Service) auditAppEmailSend(ctx context.Context, rt *appRuntime, actionID string, id *Identity, snap emailSendAuditSnap, err error) {
	target := rt.Slug + ".action:" + actionID
	meta := map[string]any{
		"app":    rt.Slug,
		"action": actionID,
	}
	if snap.recipients > 0 {
		meta["recipients"] = snap.recipients
	}
	if len(snap.addresses) > 0 {
		meta["addresses"] = snap.addresses
	}
	if snap.subject != "" {
		meta["subject"] = snap.subject
	}
	outcome, httpSt := "queued", 0
	if err != nil {
		outcome, httpSt = emailSendOutcome(err)
	}
	meta["outcome"] = outcome
	actorID := ""
	if id != nil {
		actorID = id.UserID
	}
	actor := ""
	if actorID == "" {
		actor = "system"
	}
	if err != nil {
		s.AuditDenied(ctx, rt.WorkspaceID, actorID, "app.email_send", target, httpSt, meta)
		return
	}
	s.Audit(ctx, rt.WorkspaceID, actorID, actor, "app.email_send", target, meta)
}

func emailSendOutcome(err error) (outcome string, httpStatus int) {
	if err == nil {
		return "queued", 0
	}
	e, ok := AsError(err)
	if !ok {
		return "failed", 500
	}
	if e.Status == 429 {
		return "rate_limited", 429
	}
	if e.Status == 503 && e.Code == errEmailFromNotConfigured.Code {
		return "unconfigured", 503
	}
	if e.Status >= 400 && e.Status < 500 {
		return "denied", e.Status
	}
	return "failed", e.Status
}

func truncateEmailAuditSubject(subj string) string {
	if utf8.RuneCountInString(subj) <= emailMaxSubjectRunes {
		return subj
	}
	var n int
	for i := range subj {
		if n >= emailMaxSubjectRunes {
			return subj[:i]
		}
		n++
	}
	return subj
}

func (snap *emailSendAuditSnap) noteBatch(batch emailRecipientBatch, subj string) {
	snap.recipients += len(batch.To) + len(batch.Cc) + len(batch.Bcc)
	if snap.subject == "" && subj != "" {
		snap.subject = truncateEmailAuditSubject(subj)
	}
	for _, list := range [][]string{batch.To, batch.Cc, batch.Bcc} {
		for _, a := range list {
			if len(snap.addresses) >= 10 {
				return
			}
			snap.addresses = append(snap.addresses, strings.ToLower(a))
		}
	}
}

func validateRenderedEmailContent(subj, text, htmlBody string) error {
	if strings.ContainsAny(subj, "\r\n") {
		return errf(400, "email subject cannot contain line breaks")
	}
	if utf8.RuneCountInString(subj) > emailMaxSubjectRunes {
		return errf(400, "email subject is too long")
	}
	if len(text) > emailMaxBodyBytes {
		return errf(400, "email text body is too large")
	}
	if len(htmlBody) > emailMaxBodyBytes {
		return errf(400, "email html body is too large")
	}
	return nil
}

func validateRenderedReplyTo(replyTo string) error {
	replyTo = strings.TrimSpace(replyTo)
	if replyTo == "" {
		return nil
	}
	if strings.ContainsAny(replyTo, "\r\n") {
		return errf(400, "invalid reply_to address")
	}
	if _, err := mail.ParseAddress(replyTo); err != nil {
		return errf(400, "invalid reply_to address")
	}
	return nil
}

func (s *Service) enqueueAfterCommitEmails(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, argMap map[string]*manifest.Arg, args map[string]any, binds, stepVars map[string]string, id *Identity, correlationID string) (emailSendAuditSnap, error) {
	var snap emailSendAuditSnap
	if len(a.AfterCommit) == 0 {
		return snap, nil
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
		if em.ToQuery != "" {
			if err := checkQueryRequire(rt.C.Queries[em.ToQuery], id); err != nil {
				return snap, err
			}
		}
		recipients, err := s.resolveEmailRecipients(ctx, tx, rt, a, em, argMap, binds, vals)
		if err != nil {
			return snap, err
		}
		for _, batch := range recipients {
			batchVals := batch.vals
			if batchVals == nil {
				batchVals = vals
			}
			subj, text, htmlBody, err := resolveEmailContent(em, templates, batchVals, rt.M)
			if err != nil {
				return snap, err
			}
			snap.noteBatch(batch, subj)
			idem := em.IdempotencyKey
			if idem == "" {
				h := sha256.Sum256([]byte(strings.Join(batch.To, ",") + fmt.Sprint(batch.rowIndex) + correlationID)) // correlationID: each invocation sends; only an explicit idempotency_key dedupes
				idem = fmt.Sprintf("%s:%s:%d:%d:%s", rt.Slug, a.ID, i, batch.rowIndex, hex.EncodeToString(h[:8]))
			} else {
				rendered, err := renderEmailTemplate(idem, batchVals, false)
				if err != nil {
					return snap, err
				}
				idem = rt.Slug + ":" + a.ID + ":" + rendered
			}
			from := strings.TrimSpace(em.From)
			if from == "" {
				from, err = s.defaultFromAddress(ctx, rt.WorkspaceID)
				if err != nil {
					return snap, err
				}
			}
			if err := s.checkEmailFrom(ctx, rt.WorkspaceID, from); err != nil {
				return snap, err
			}
			if err := s.checkEmailDailyQuota(ctx, tx, rt.WorkspaceID, len(batch.To)+len(batch.Cc)+len(batch.Bcc)); err != nil {
				return snap, err
			}
			msgID := fmt.Sprintf("<%s@flutics>", events.NewID())
			attJSON, err := s.buildEmailAttachments(ctx, tx, rt, em, argMap, args, batch.vals, id)
			if err != nil {
				return snap, err
			}
			replyTo, err := renderEmailTemplate(em.ReplyTo, batchVals, false)
			if err != nil {
				return snap, err
			}
			replyTo = strings.TrimSpace(replyTo)
			if err := validateRenderedReplyTo(replyTo); err != nil {
				return snap, err
			}
			var outID string
			err = tx.QueryRow(ctx, `insert into flutics.email_outbox(
				org_id, workspace_id, app_id, app_slug, action_id, step, correlation_id, idempotency_key,
				from_addr, reply_to, to_addrs, cc_addrs, bcc_addrs, subject, text_body, html_body, attachments, message_id, created_by)
				values ((select w.org_id from flutics.workspaces w where w.id = $1),$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
				on conflict (workspace_id, idempotency_key) do nothing
				returning id`, rt.WorkspaceID, rt.AppID, rt.Slug, a.ID, i, correlationID, idem,
				from, nullStr(replyTo), batch.To, batch.Cc, batch.Bcc, subj, text, htmlBody, attJSON, msgID, nullStr(id.UserID)).Scan(&outID)
			if err != nil && !noRows(err) {
				return snap, err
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
	return snap, nil
}

type emailRecipientBatch struct {
	To, Cc, Bcc []string
	vals        map[string]string
	rowIndex    int
}

func emailVals(rt *appRuntime, id *Identity, binds, stepVars map[string]string) map[string]string {
	vals := webhookVals(rt, "", id, binds, stepVars)
	vals["now"] = time.Now().UTC().Format(time.RFC3339)
	vals["today"] = time.Now().UTC().Format("2006-01-02")
	return vals
}

func forbiddenEmailRecipientField(anon bool, raw string) error {
	if !anon {
		return nil
	}
	if manifest.EmailRecipientUsesForbiddenTemplateKey(raw) {
		return errf(400, "anonymous or external actions cannot use dynamic email recipients")
	}
	return nil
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
	var spans []valueSpan
	if subj, spans, err = renderEmailTemplateSpans(subj, vals, false); err != nil {
		return "", "", "", err
	}
	if err := refuseInjectedSecretMarkers(subj, spans); err != nil {
		return "", "", "", err
	}
	if text, spans, err = renderEmailTemplateSpans(text, vals, false); err != nil {
		return "", "", "", err
	}
	if err := refuseInjectedSecretMarkers(text, spans); err != nil {
		return "", "", "", err
	}
	if htmlBody, spans, err = renderEmailTemplateSpans(htmlBody, vals, true); err != nil {
		return "", "", "", err
	}
	if err := refuseInjectedSecretMarkers(htmlBody, spans); err != nil {
		return "", "", "", err
	}
	if strings.TrimSpace(subj) == "" || (text == "" && htmlBody == "") {
		return "", "", "", errf(500, "email step needs subject and body")
	}
	if err := validateRenderedEmailContent(subj, text, htmlBody); err != nil {
		return "", "", "", err
	}
	return subj, text, htmlBody, nil
}

func renderEmailTemplate(s string, vals map[string]string, escapeHTML bool) (string, error) {
	out, _, err := renderEmailTemplateSpans(s, vals, escapeHTML)
	return out, err
}

// valueSpan marks the byte range a substituted value occupies in rendered text,
// so a later check can tell manifest-authored markers from composed ones.
type valueSpan struct{ start, end int }

// renderEmailTemplateSpans renders vals into s and reports where each value
// landed. {{secret:name}} written in the manifest is left in place for the
// send-time resolver; a value is only ever data.
func renderEmailTemplateSpans(s string, vals map[string]string, escapeHTML bool) (string, []valueSpan, error) {
	var rerr error
	var b strings.Builder
	var spans []valueSpan
	last := 0
	for _, loc := range tmplRe.FindAllStringSubmatchIndex(s, -1) {
		k := s[loc[2]:loc[3]]
		b.WriteString(s[last:loc[0]])
		last = loc[1]
		if strings.HasPrefix(k, "secret:") {
			// Left in place on purpose: the outbox row must never hold a secret,
			// so {{secret:name}} is resolved at send time in deliverEmail.
			b.WriteString(s[loc[0]:loc[1]])
			continue
		}
		v, ok := vals[k]
		if !ok {
			if strings.HasPrefix(k, "row.") {
				rerr = errf(500, "unknown template key %q", k)
			}
			b.WriteString(s[loc[0]:loc[1]])
			continue
		}
		if escapeHTML {
			v = html.EscapeString(v)
		}
		start := b.Len()
		b.WriteString(v)
		spans = append(spans, valueSpan{start, b.Len()})
	}
	b.WriteString(s[last:])
	return b.String(), spans, rerr
}

// refuseInjectedSecretMarkers rejects a secret marker that exists only because a
// value was substituted: a caller could otherwise compose {{secret:name}} from
// manifest text plus an argument and mail the secret to a chosen address.
func refuseInjectedSecretMarkers(rendered string, spans []valueSpan) error {
	for _, loc := range tmplRe.FindAllStringSubmatchIndex(rendered, -1) {
		if !strings.HasPrefix(rendered[loc[2]:loc[3]], "secret:") {
			continue
		}
		for _, sp := range spans {
			if loc[0] < sp.end && sp.start < loc[1] {
				return errf(400, "values cannot contain {{secret:...}} placeholders")
			}
		}
	}
	return nil
}

func (s *Service) resolveEmailRecipients(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, em *manifest.EmailStep, argMap map[string]*manifest.Arg, binds, vals map[string]string) ([]emailRecipientBatch, error) {
	anon := a.AllowAnonymous || a.AllowExternal || rt.M.Access.Public || rt.M.Access.External
	for _, raw := range append(append([]string{}, em.To...), append(em.Cc, em.Bcc...)...) {
		if err := forbiddenEmailRecipientField(anon, raw); err != nil {
			return nil, err
		}
	}
	var batches []emailRecipientBatch
	addrs := func(list []string, vmap map[string]string) ([]string, error) {
		out := []string{}
		seen := map[string]bool{}
		for _, raw := range list {
			rendered, err := renderEmailTemplate(raw, vmap, false)
			if err != nil {
				return nil, err
			}
			for _, part := range strings.Split(rendered, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				if anon && (manifest.EmailRecipientUsesForbiddenTemplateKey(raw) || strings.Contains(part, "{{")) {
					return nil, errf(400, "anonymous or external actions cannot use dynamic email recipients")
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
	to, err := addrs(em.To, vals)
	if err != nil {
		return nil, err
	}
	cc, err := addrs(em.Cc, vals)
	if err != nil {
		return nil, err
	}
	bcc, err := addrs(em.Bcc, vals)
	if err != nil {
		return nil, err
	}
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
		for ri, row := range rows {
			rowVals := map[string]string{}
			for k, v := range vals {
				rowVals[k] = v
			}
			for k, v := range row {
				rowVals["row."+k] = v
			}
			emailRaw, ok := row["email"]
			if !ok {
				return nil, errf(400, "to_query must return an email column")
			}
			parsed, err := mail.ParseAddress(strings.TrimSpace(emailRaw))
			if err != nil {
				return nil, errf(400, "invalid email address %q", emailRaw)
			}
			if em.PerRow {
				batches = append(batches, emailRecipientBatch{To: []string{parsed.Address}, Cc: cc, Bcc: bcc, vals: rowVals, rowIndex: ri})
			} else {
				to = append(to, parsed.Address)
			}
		}
	}
	if len(to) == 0 && len(batches) == 0 {
		return nil, errf(400, "email step needs recipients")
	}
	if len(batches) == 0 {
		batches = append(batches, emailRecipientBatch{To: to, Cc: cc, Bcc: bcc, vals: vals, rowIndex: 0})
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
	cq := rt.C.Queries[q.ID]
	if cq == nil {
		return nil, errf(404, "query %q not compiled", q.ID)
	}
	if err := s.setSessionRole(ctx, tx, rt); err != nil {
		return nil, err
	}
	// Same identifiers the query API sets, so an email-driven statement is
	// traceable to its manifest query.
	ctx = tracing.WithQuerySpanAttrs(ctx, rt.AppID, q.ID)
	params := make([]any, len(cq.Params))
	for i, name := range cq.Params {
		a := cq.Args[name]
		if a != nil && a.Source == "session" {
			switch name {
			case "user_id":
				params[i] = binds["user_id"]
			case "user_email":
				params[i] = binds["user_email"]
			}
			continue
		}
		if v, ok := binds[name]; ok {
			params[i] = v
		}
	}
	rows, err := tx.Query(ctx, cq.SQL, params...)
	if err != nil {
		_, _ = tx.Exec(ctx, "reset role")
		return nil, err
	}
	desc := rows.FieldDescriptions()
	out := []map[string]string{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			rows.Close()
			_, _ = tx.Exec(ctx, "reset role")
			return nil, err
		}
		row := map[string]string{}
		for i, fd := range desc {
			if vals[i] != nil {
				row[string(fd.Name)] = fmt.Sprint(vals[i])
			}
		}
		out = append(out, row)
		if len(out) >= 500 {
			break
		}
	}
	err = rows.Err()
	rows.Close()
	_, _ = tx.Exec(ctx, "reset role")
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) checkEmailDailyQuota(ctx context.Context, tx pgx.Tx, wsID string, recipientCount int) error {
	if recipientCount <= 0 {
		recipientCount = 1
	}
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('email_quota:' || $1::text))`, wsID); err != nil {
		return err
	}
	maxDay := 2000
	var n int
	_ = s.DB.QueryRow(ctx, `select max_per_day from flutics.workspace_email_settings where workspace_id = $1`, wsID).Scan(&maxDay)
	err := tx.QueryRow(ctx, `select coalesce(sum(cardinality(to_addrs)+cardinality(cc_addrs)+cardinality(bcc_addrs)),0)::int from flutics.email_outbox where workspace_id = $1 and created_at >= date_trunc('day', now())`, wsID).Scan(&n)
	if err != nil {
		return err
	}
	if n+recipientCount > maxDay {
		return errf(429, "email_quota_exceeded")
	}
	return nil
}

func (s *Service) defaultFromAddress(ctx context.Context, wsID string) (string, error) {
	var from string
	err := s.DB.QueryRow(ctx, `select from_address from flutics.workspace_email_settings where workspace_id = $1`, wsID).Scan(&from)
	if err == nil && from != "" {
		return from, nil
	}
	var cfg []byte
	_ = s.DB.QueryRow(ctx, `select config from flutics.instance_settings where key = 'email'`).Scan(&cfg)
	var m map[string]any
	if json.Unmarshal(cfg, &m) == nil {
		if v, _ := m["from_address"].(string); v != "" {
			return v, nil
		}
	}
	return "", errEmailFromNotConfigured
}

func (s *Service) checkEmailFrom(ctx context.Context, wsID, from string) error {
	addr, err := mail.ParseAddress(from)
	if err != nil {
		return errf(400, "invalid from address")
	}
	from = strings.ToLower(addr.Address)
	var configured string
	var allowed []string
	var useInst bool
	_ = s.DB.QueryRow(ctx, `select from_address, allowed_from, use_instance_smtp from flutics.workspace_email_settings where workspace_id = $1`, wsID).
		Scan(&configured, &allowed, &useInst)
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
	if useInst {
		inst, _, _, _ := s.loadInstanceEmailConfig(ctx)
		if v, _ := inst["from_address"].(string); v != "" && strings.EqualFold(v, from) {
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
		fn, err := renderEmailTemplate(orDefault(a.Filename, a.File), vals, false)
		if err != nil {
			return nil, err
		}
		var ct string
		var size int64
		if err := tx.QueryRow(ctx, `select content_type, byte_size from flutics.app_uploads where id = $1`, upID).Scan(&ct, &size); err != nil {
			return nil, err
		}
		total += size
		if total > 10*1024*1024 {
			return nil, errf(400, "attachments exceed 10 MiB")
		}
		metas = append(metas, attMeta{UploadID: upID, Filename: fn, ContentType: ct, ByteSize: size})
		tag, err := tx.Exec(ctx, `update flutics.app_uploads set expires_at = greatest(expires_at, now() + interval '7 days'), consumed_at = now() where id = $1 and consumed_at is null`, upID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, errf(409, "upload already used")
		}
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
