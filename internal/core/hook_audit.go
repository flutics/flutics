package core

import "context"

// AuditHookCall records app.hook_call for a signed inbound hook request.
// reason is set on denials (invalid_signature, body_too_large, rate_limited, invalid_json, action_error).
func (s *Service) AuditHookCall(ctx context.Context, wsID, appSlug, actionID string, httpStatus int, reason string, actionErr error, bodyBytes int) {
	target := appSlug + ".action:" + actionID
	meta := map[string]any{
		"app":        appSlug,
		"action":     actionID,
		"body_bytes": bodyBytes,
	}
	if actionErr == nil && httpStatus < 400 {
		meta["outcome"] = "ok"
		if httpStatus > 0 {
			meta["status"] = httpStatus
		}
		s.Audit(ctx, wsID, "", "hook", "app.hook_call", target, meta)
		return
	}
	st := httpStatus
	if st <= 0 {
		st = 500
	}
	var rowOutcome string
	if st >= 400 && st < 500 {
		rowOutcome = "denied"
		meta["outcome"] = "denied"
	} else {
		rowOutcome = "error"
		meta["outcome"] = "error"
	}
	meta["status"] = st
	if reason != "" {
		meta["reason"] = reason
	}
	s.recordAudit(ctx, wsID, "", "hook", "app.hook_call", target, rowOutcome, st, meta)
}
