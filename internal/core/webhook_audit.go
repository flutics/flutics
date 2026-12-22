package core

import (
	"context"
	"net/url"

	"github.com/flutics/flutics/internal/config"
)

func webhookHostname(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return u.Hostname()
}

func webhookWillSign(signName, signPlain string, cfg config.Config) bool {
	if signName == "" {
		return false
	}
	if signPlain != "" {
		return true
	}
	return len(config.WebhookSigningSecrets(signName, cfg)) > 0
}

func webhookCallOutcome(err error, httpStatus int) (metaOutcome string, st int) {
	if err == nil {
		if httpStatus >= 400 && httpStatus < 500 {
			return "denied", httpStatus
		}
		if httpStatus >= 500 {
			return "failed", httpStatus
		}
		return "ok", httpStatus
	}
	if e, ok := AsError(err); ok && e.Status > 0 {
		if e.Status >= 400 && e.Status < 500 {
			return "denied", e.Status
		}
		return "failed", e.Status
	}
	return "failed", 502
}

func (s *Service) auditAppWebhookCall(ctx context.Context, wsID, appSlug, actionID string, id *Identity, method, host string, signed bool, attempt, httpStatus int, err error, optional bool) {
	// An optional webhook skips an unset secret; that is not a delivery.
	if e, ok := AsError(err); ok && optional && e.Code == codeSecretUnset {
		return
	}
	target := appSlug + ".action:" + actionID
	meta := map[string]any{
		"app":    appSlug,
		"action": actionID,
		"method": method,
		"host":   host,
		"signed": signed,
	}
	if attempt > 0 {
		meta["attempt"] = attempt
	}
	metaOutcome, st := webhookCallOutcome(err, httpStatus)
	meta["outcome"] = metaOutcome
	if metaOutcome == "ok" {
		if httpStatus > 0 {
			meta["status"] = httpStatus
		}
	} else if st > 0 {
		meta["status"] = st
	}
	actorID := ""
	if id != nil {
		actorID = id.UserID
	}
	actor := ""
	if actorID == "" {
		actor = "system"
	}
	if err != nil || httpStatus >= 400 {
		if st <= 0 {
			st = 502
		}
		outcome := "denied"
		if metaOutcome == "failed" {
			outcome = "error"
		}
		s.recordAudit(ctx, wsID, actorID, "", "app.webhook_call", target, outcome, st, meta)
		return
	}
	s.Audit(ctx, wsID, actorID, actor, "app.webhook_call", target, meta)
}
