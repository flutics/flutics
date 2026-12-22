package core

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/jackc/pgx/v5"
)

func (s *Service) renderSyncWebhookRequest(ctx context.Context, rt *appRuntime, req *manifest.WebhookRequest, vals map[string]string) (target string, payload []byte, headers map[string]string, sign string, err error) {
	urlS, body, hdrs, sign, slots, slotCtx, err := renderWebhookRequest(req, vals)
	if err != nil {
		return "", nil, nil, "", err
	}
	urlS, err = s.applySecretMarkers(ctx, rt, urlS, slots, slotCtx, "webhook")
	if err != nil {
		return "", nil, nil, "", err
	}
	if len(body) > 0 {
		rendered, err := s.applySecretMarkers(ctx, rt, string(body), slots, slotCtx, "webhook")
		if err != nil {
			return "", nil, nil, "", err
		}
		body = []byte(rendered)
	}
	for k, v := range hdrs {
		rv, err := s.applySecretMarkers(ctx, rt, v, slots, slotCtx, "webhook")
		if err != nil {
			return "", nil, nil, "", err
		}
		hdrs[k] = rv
	}
	return urlS, body, hdrs, sign, nil
}

// codeSecretUnset marks a vault secret that is declared but has no value.
const codeSecretUnset = "secret_unset"

func (s *Service) deliverEventWebhook(ctx context.Context, ev events.Event, attempt int) error {
	if ev.Delivery == nil || ev.Delivery.Webhook == nil {
		return nil
	}
	w := ev.Delivery.Webhook
	err := s.sendEventWebhook(ctx, ev, w, attempt)
	if e, ok := AsError(err); ok && w.Optional && e.Code == codeSecretUnset {
		slog.Info("optional webhook skipped: secret not configured", "event", ev.ID, "app", w.AppSlug, "action", w.ActionID, "msg", e.Msg)
		return nil
	}
	return err
}

func (s *Service) sendEventWebhook(ctx context.Context, ev events.Event, w *events.EventWebhook, attempt int) error {
	rt, err := s.runtimeFor(ctx, ev.AppID)
	if err != nil {
		s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev),
			strings.ToUpper(orDefault(w.Method, "POST")), "", false, attempt, 0, err, w.Optional)
		return err
	}
	target, err := s.applySecretMarkers(ctx, rt, w.URL, w.SecretSlots, w.SecretSlotContext, "webhook")
	// Host from the template: a resolved {{secret:}} must never reach the audit row.
	host := webhookHostname(w.URL)
	method := strings.ToUpper(orDefault(w.Method, "POST"))
	if err != nil {
		s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev), method, host,
			false, attempt, 0, err, w.Optional)
		return err
	}
	body := w.Body
	if len(body) > 0 {
		rendered, err := s.applySecretMarkers(ctx, rt, string(body), w.SecretSlots, w.SecretSlotContext, "webhook")
		if err != nil {
			s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev), method, host,
				webhookWillSign(w.Sign, "", s.Cfg), attempt, 0, err, w.Optional)
			return err
		}
		body = []byte(rendered)
	}
	// The event id is stable across retries so receivers can deduplicate.
	headers := map[string]string{"Flutics-Delivery": ev.ID}
	for k, v := range w.Headers {
		rv, err := s.applySecretMarkers(ctx, rt, v, w.SecretSlots, w.SecretSlotContext, "webhook")
		if err != nil {
			s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev), method, host,
				webhookWillSign(w.Sign, "", s.Cfg), attempt, 0, err, w.Optional)
			return err
		}
		headers[k] = rv
	}
	signName := w.Sign
	signPlain := ""
	if signName != "" {
		var err error
		signPlain, err = s.resolveWebhookSigningSecret(ctx, rt, signName)
		if err != nil {
			s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev), method, host,
				false, attempt, 0, err, w.Optional)
			return err
		}
	}
	signed := webhookWillSign(signName, signPlain, s.Cfg)
	status, err := s.sendWebhookHTTP(ctx, ev.WorkspaceID, w.Method, target, headers, body, signName, signPlain, w.AppSlug, w.ActionID, w.CorrelationID)
	s.auditAppWebhookCall(ctx, ev.WorkspaceID, w.AppSlug, w.ActionID, eventWebhookActor(ev), method, host, signed, attempt, status, err, w.Optional)
	if err != nil {
		return err
	}
	if status >= 400 {
		return errf(status, "webhook returned HTTP %d", status)
	}
	return nil
}

func eventWebhookActor(ev events.Event) *Identity {
	if ev.Actor.ID == "" {
		return nil
	}
	return &Identity{UserID: ev.Actor.ID, Email: ev.Actor.Email}
}

func (s *Service) sendWebhookHTTP(ctx context.Context, wsID, method, target string, headers map[string]string, payload []byte, signName, signPlain, appSlug, actionID, correlationID string) (int, error) {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return 0, errf(400, "invalid webhook URL")
	}
	if signName != "" && signPlain == "" && len(config.WebhookSigningSecrets(signName, s.Cfg)) == 0 {
		return 0, errf(500, "webhook signing secret %q is not configured", signName)
	}
	got, err := s.doWebhook(ctx, wsID, method, u, headers, payload, signName, signPlain, appSlug, actionID, correlationID, defaultWebhookTimeout, false)
	if err != nil {
		return 0, err
	}
	return got.Status, nil
}

func (s *Service) enqueueAfterCommitWebhooks(ctx context.Context, tx pgx.Tx, rt *appRuntime, a *manifest.Action, binds, stepVars map[string]string, id *Identity, correlationID string) error {
	if len(a.AfterCommit) == 0 {
		return nil
	}
	vals := webhookVals(rt, a.ID, id, binds, stepVars)
	actor := events.Actor{ID: id.UserID, Email: id.Email, Kind: "user"}
	for _, step := range a.AfterCommit {
		if step.Webhook == nil {
			continue
		}
		target, body, headers, _, secretSlots, slotCtx, err := renderWebhookRequest(step.Webhook, vals)
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"action": a.ID, "correlation_id": correlationID})
		ev := events.Event{
			WorkspaceID: rt.WorkspaceID,
			AppID:       rt.AppID,
			App:         rt.Slug,
			Type:        a.ID + ".after_commit",
			Payload:     json.RawMessage(payload),
			Actor:       actor,
			Delivery: &events.EventDelivery{
				Webhook: &events.EventWebhook{
					Method:            orDefault(step.Webhook.Method, "POST"),
					URL:               target,
					Headers:           headers,
					Body:              body,
					Sign:              step.Webhook.Sign,
					SecretSlots:       secretSlots,
					SecretSlotContext: slotCtx,
					AppSlug:           rt.Slug,
					ActionID:          a.ID,
					CorrelationID:     correlationID,
					Optional:          step.Webhook.Optional,
				},
			},
		}
		if _, err := s.Bus.PublishTx(ctx, tx, ev); err != nil {
			return err
		}
	}
	return nil
}

func webhookVals(rt *appRuntime, actionID string, id *Identity, binds, stepVars map[string]string) map[string]string {
	vals := map[string]string{"user.id": id.UserID, "user.email": id.Email, "user.name": id.Name, "app.slug": rt.Slug}
	for k, v := range binds {
		vals["args."+k] = v
	}
	for k, v := range stepVars {
		vals["args."+k] = v
	}
	return vals
}

func renderWebhookRequest(req *manifest.WebhookRequest, vals map[string]string) (url string, body []byte, headers map[string]string, sign string, secretSlots, slotCtx map[string]string, err error) {
	secretSlots = map[string]string{}
	slotCtx = map[string]string{}
	render := func(s, slotKind string) (string, error) {
		s = reserveManifestSecretPlaceholders(s, secretSlots, slotCtx, slotKind)
		var rerr error
		out := tmplRe.ReplaceAllStringFunc(s, func(m string) string {
			k := tmplRe.FindStringSubmatch(m)[1]
			if strings.HasPrefix(k, "secret:") {
				rerr = errf(500, "secret placeholder must be declared in manifest")
				return m
			}
			if v, ok := vals[k]; ok {
				if slotKind == secretSlotJSON {
					// Every body template sits inside a JSON string.
					return escapeSecretForSlot(v, secretSlotJSON)
				}
				return v
			}
			rerr = errf(500, "unknown template key %q", k)
			return m
		})
		return out, rerr
	}
	urlTmpl := reserveManifestSecretPlaceholders(req.URL, secretSlots, slotCtx, secretSlotURL)
	target, err := renderWebhookURL(urlTmpl, vals)
	if err != nil {
		return "", nil, nil, "", nil, nil, err
	}
	if req.Body != nil {
		b, _ := json.Marshal(req.Body)
		rendered, err := render(string(b), secretSlotJSON)
		if err != nil {
			return "", nil, nil, "", nil, nil, err
		}
		body = []byte(rendered)
	}
	headers = map[string]string{}
	for k, v := range req.Headers {
		rv, err := render(v, secretSlotHeader)
		if err != nil {
			return "", nil, nil, "", nil, nil, err
		}
		headers[k] = rv
	}
	return target, body, headers, req.Sign, secretSlots, slotCtx, nil
}
