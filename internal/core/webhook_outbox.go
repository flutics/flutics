package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func (s *Service) deliverEventWebhook(ctx context.Context, ev events.Event, _ int) error {
	if ev.Delivery == nil || ev.Delivery.Webhook == nil {
		return nil
	}
	w := ev.Delivery.Webhook
	status, err := s.sendWebhookHTTP(ctx, w.Method, w.URL, w.Headers, w.Body, w.Sign, w.AppSlug, w.ActionID, w.CorrelationID)
	if err != nil {
		return err
	}
	if status >= 400 {
		return errf(status, "webhook returned HTTP %d", status)
	}
	return nil
}

func (s *Service) sendWebhookHTTP(ctx context.Context, method, target string, headers map[string]string, payload []byte, signName, appSlug, actionID, correlationID string) (int, error) {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return 0, errf(400, "invalid webhook URL")
	}
	allowed := false
	for _, h := range s.Cfg.WebhookAllow {
		if strings.EqualFold(h, u.Hostname()) {
			allowed = true
		}
	}
	if !allowed {
		return 0, errf(403, "webhook host %s is not in the egress allowlist", u.Hostname())
	}
	var body io.Reader
	if len(payload) > 0 {
		body = bytes.NewReader(payload)
	}
	signing := s.Cfg.WebhookSigning
	if signName != "" {
		signing = os.Getenv("MEADOW_SECRET_" + strings.ToUpper(signName))
		if signing == "" {
			return 0, errf(500, "webhook signing secret %q is not configured", signName)
		}
	}
	method = strings.ToUpper(orDefault(method, "POST"))
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Meadow-Webhooks/1")
	deliveryID := events.NewID()
	req.Header.Set("Meadow-Delivery", deliveryID)
	if appSlug != "" {
		req.Header.Set("Meadow-App", appSlug)
	}
	if actionID != "" {
		req.Header.Set("Meadow-Action", actionID)
	}
	if correlationID != "" {
		req.Header.Set("Meadow-Correlation", correlationID)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if signing != "" {
		req.Header.Set(auth.SignatureHeader, auth.SignWebhook(signing, time.Now().Unix(), payload))
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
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
		target, body, headers, _, err := renderWebhookRequest(step.Webhook, vals)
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
					Method:        orDefault(step.Webhook.Method, "POST"),
					URL:           target,
					Headers:       headers,
					Body:          body,
					Sign:          step.Webhook.Sign,
					AppSlug:       rt.Slug,
					ActionID:      a.ID,
					CorrelationID: correlationID,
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

func renderWebhookRequest(req *manifest.WebhookRequest, vals map[string]string) (url string, body []byte, headers map[string]string, sign string, err error) {
	render := func(s string) (string, error) {
		var rerr error
		out := tmplRe.ReplaceAllStringFunc(s, func(m string) string {
			k := tmplRe.FindStringSubmatch(m)[1]
			if name, ok := strings.CutPrefix(k, "secret:"); ok {
				v := os.Getenv("MEADOW_SECRET_" + strings.ToUpper(name))
				if v == "" {
					rerr = errf(500, "webhook secret %q is not configured", name)
				}
				return v
			}
			return vals[k]
		})
		return out, rerr
	}
	target, err := render(req.URL)
	if err != nil {
		return "", nil, nil, "", err
	}
	if req.Body != nil {
		b, _ := json.Marshal(req.Body)
		rendered, err := render(string(b))
		if err != nil {
			return "", nil, nil, "", err
		}
		body = []byte(rendered)
	}
	headers = map[string]string{}
	for k, v := range req.Headers {
		rv, err := render(v)
		if err != nil {
			return "", nil, nil, "", err
		}
		headers[k] = rv
	}
	return target, body, headers, req.Sign, nil
}
