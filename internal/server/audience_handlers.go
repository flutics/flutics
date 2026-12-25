package server

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/approute"
	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

const externalPerm = "external"

func (s *Server) rejectExternalPrincipal(ctx context.Context, p *Principal, rt Route) error {
	if p == nil || p.UserID == "" || !s.Svc.ExternalUserID(ctx, p.UserID) {
		return nil
	}
	if strings.Contains(rt.Path, "/mcp") {
		return &core.Error{Status: 403, Code: "forbidden", Msg: "external users cannot use MCP"}
	}
	if !strings.Contains(rt.Path, "{ws}") {
		return &core.Error{Status: 403, Code: "forbidden", Msg: "external users cannot use this endpoint"}
	}
	if rt.Perm != "" && !strings.Contains(rt.Perm, externalPerm) {
		return &core.Error{Status: 403, Code: "forbidden", Msg: "external users cannot use this endpoint"}
	}
	return nil
}

func (s *Server) listExternalApps(c *Ctx) error {
	if !c.External {
		return &core.Error{Status: 403, Msg: "external users only"}
	}
	apps, err := s.Svc.ListExternalApps(c.R.Context(), c.WS.ID, c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(apps)
}

func (s *Server) listExternalUsers(c *Ctx) error {
	if err := c.Need(rbac.UsersRead); err != nil {
		return err
	}
	us, err := s.Svc.ListExternalUsers(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(us)
}

func (s *Server) listExternalInvites(c *Ctx) error {
	if err := c.Need(rbac.UsersRead); err != nil {
		return err
	}
	invites, err := s.Svc.ListPendingExternalInvites(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	if invites == nil {
		invites = []*core.PendingExternalInvite{}
	}
	return c.OK(invites)
}

func (s *Server) revokeExternalInvite(c *Ctx) error {
	if err := c.Need(rbac.UsersDelete); err != nil {
		return err
	}
	if err := s.Svc.RevokeExternalInvite(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	c.W.WriteHeader(204)
	return nil
}

func (s *Server) inviteExternalUser(c *Ctx) error {
	if err := c.Need(rbac.UsersCreate); err != nil {
		return err
	}
	var in struct {
		Email    string   `json:"email"`
		Name     string   `json:"name"`
		Password string   `json:"password"`
		Apps     []string `json:"apps"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	appIDs := []string{}
	for _, slug := range in.Apps {
		a, err := s.Svc.FindAppInWorkspace(c.R.Context(), core.WorkspaceID(c.WS.ID), slug)
		if err != nil {
			return &core.Error{Status: 400, Msg: "unknown app " + slug}
		}
		appIDs = append(appIDs, a.ID)
	}
	u, tok, err := s.Svc.CreateExternalUser(c.R.Context(), c.WS.OrgID, c.WS.ID, in.Email, in.Name, in.Password, c.P.UserID, appIDs)
	if err != nil {
		return err
	}
	return c.JSON(201, map[string]any{"user": u, "invite_token": tok})
}

func (s *Server) getAppAudience(c *Ctx) error {
	if err := c.Need(rbac.AppsRead); err != nil {
		return err
	}
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	aud, err := s.Svc.GetAppAudience(c.R.Context(), a.ID)
	if err != nil {
		return err
	}
	return c.OK(aud)
}

func (s *Server) putAppAudience(c *Ctx) error {
	if err := c.Need(rbac.AppsUpdate); err != nil {
		return err
	}
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	detail, err := s.Svc.GetApp(c.R.Context(), core.WorkspaceID(c.WS.ID), core.AppSlug(a.Slug))
	if err != nil {
		return err
	}
	if detail.Manifest == nil {
		return &core.Error{Status: 500, Msg: "app manifest missing"}
	}
	var in core.SetAppAudienceInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	aud, err := s.Svc.SetAppAudience(c.R.Context(), c.WS.ID, a.ID, c.P.UserID, detail.Manifest, in)
	if err != nil {
		return err
	}
	return c.OK(aud)
}

func (s *Server) acceptInvite(c *Ctx) error {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	u, err := s.Svc.AcceptExternalInvite(c.R.Context(), in.Token, in.Password)
	if err != nil {
		return err
	}
	tok, sess, err := s.Svc.CreateSession(c.R.Context(), u.ID, s.clientIP(c.R), c.R.UserAgent())
	if err != nil {
		return err
	}
	s.setSessionCookie(c.W, tok, int(time.Until(sess.ExpiresAt).Seconds()))
	return c.OK(map[string]any{"user": u})
}

func (s *Server) auditHookCall(c *Ctx, wsID, appSlug, appID, actionID string, httpStatus int, reason string, actionErr error, bodyBytes int) {
	ctx := c.R.Context()
	// Unauthenticated rejections are capped per app+IP+reason so a caller who
	// only knows public slugs cannot flood the audit log; 429s are sampled harder.
	if httpStatus == 429 || reason == "body_too_large" || reason == "invalid_signature" {
		n := 10
		if httpStatus == 429 {
			n = 1
		}
		if !s.Svc.Limiter.Allow(ctx, "hook:audit:"+reason+":"+appID+":"+s.clientIP(c.R), n, time.Minute) {
			return
		}
	}
	if len(actionID) > 64 {
		actionID = actionID[:64]
	}
	s.Svc.AuditHookCall(ctx, wsID, appSlug, actionID, httpStatus, reason, actionErr, bodyBytes)
}

// hookAction runs a hook action (manifest `hook:`) for a signed inbound webhook.
// The raw body must carry a valid Flutics-Signature made with the action's hook
// secret; the app does not need to be public. Failed attempts are rate limited
// per client IP, successful ones are limited per app.
func (s *Server) hookAction(c *Ctx) error {
	ctx := c.R.Context()
	// Unknown workspace, app and bad signature look the same to a caller.
	ws, err := s.Svc.GetWorkspace(ctx, c.Param("ws"))
	if err != nil {
		return &core.Error{Status: 401, Msg: "invalid signature"}
	}
	a, err := s.Svc.FindAppInWorkspace(ctx, core.WorkspaceID(ws.ID), c.Param("slug"))
	if err != nil {
		return &core.Error{Status: 401, Msg: "invalid signature"}
	}
	actionID := c.Param("id")
	const maxHook = 1 << 20
	body, err := io.ReadAll(io.LimitReader(c.R.Body, maxHook+1))
	if err != nil || len(body) > maxHook {
		s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, 413, "body_too_large", nil, len(body))
		return &core.Error{Status: 413, Msg: "body too large"}
	}
	if err := s.Svc.VerifyActionHook(ctx, a.ID, actionID, c.R.Header.Get(auth.SignatureHeader), body); err != nil {
		if e, ok := core.AsError(err); ok && e.Status == 401 &&
			!s.Svc.Limiter.Allow(ctx, "hook:bad:"+s.clientIP(c.R), 30, time.Minute) {
			s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, 429, "rate_limited", nil, len(body))
			return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
		}
		reason, st := "invalid_signature", 401
		if e, ok := core.AsError(err); ok && e.Status > 0 && e.Status != 401 {
			reason, st = "action_error", e.Status
		}
		s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, st, reason, err, len(body))
		return err
	}
	if !s.Svc.Limiter.Allow(ctx, "hook:app:"+a.ID, 1200, time.Minute) {
		s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, 429, "rate_limited", nil, len(body))
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	var in callBody
	if len(body) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, 400, "invalid_json", nil, len(body))
			return &core.Error{Status: 400, Msg: "invalid JSON body"}
		}
	}
	if in.Args == nil {
		in.Args = map[string]any{}
	}
	opts := &core.ActionRunOpts{IdempotencyKey: c.R.Header.Get("Idempotency-Key")}
	res, err := s.Svc.RunAction(ctx, a.ID, actionID, in.Args, core.HookIdentity(), opts)
	if err != nil {
		st := 500
		if e, ok := core.AsError(err); ok && e.Status > 0 {
			st = e.Status
		}
		s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, st, "action_error", err, len(body))
		return err
	}
	s.auditHookCall(c, ws.ID, a.Slug, a.ID, actionID, 200, "", nil, len(body))
	return c.OK(res)
}

func (s *Server) publicAppToken(c *Ctx) error {
	ctx := c.R.Context()
	if !s.Svc.Limiter.Allow(ctx, "pub:tok:"+s.clientIP(c.R), 60, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	ws, err := s.Svc.GetWorkspace(ctx, c.Param("ws"))
	if err != nil {
		return err
	}
	a, err := s.Svc.FindAppInWorkspace(ctx, core.WorkspaceID(ws.ID), c.Param("slug"))
	if err != nil {
		return &core.Error{Status: 404, Msg: "app not found"}
	}
	detail, err := s.Svc.GetApp(ctx, core.WorkspaceID(ws.ID), core.AppSlug(a.Slug))
	if err != nil {
		return err
	}
	if detail.Manifest == nil {
		return &core.Error{Status: 500, Msg: "app manifest missing"}
	}
	aud, err := s.Svc.GetAppAudience(ctx, a.ID)
	if err != nil {
		return err
	}
	if err := s.Svc.CheckPublicAppAccess(ctx, detail.Manifest, aud); err != nil {
		return err
	}
	var in struct {
		LinkToken string `json:"link_token"`
	}
	_ = c.Bind(&in)
	if detail.Manifest.Access.LinkCheck != "" {
		if err := s.Svc.CheckCapabilityLink(ctx, a.ID, detail.Manifest.Access.LinkCheck, in.LinkToken); err != nil {
			return err
		}
	}
	tok, exp, err := s.Svc.Ring().SignAppTokenWithLinkEpoch("", a.ID, ws.ID, in.LinkToken, s.Svc.SharesEpoch(ctx, ws.ID))
	if err != nil {
		return err
	}
	out := map[string]any{
		"token": tok, "expires_at": exp, "app_id": a.ID, "version": detail.Version, "toolchain": detail.Toolchain,
		"api_url": approute.AppAPIBase(s.Svc.PublicShellOrigin(ctx), ws.Slug, a.Slug),
	}
	if detail.ContentURL != "" {
		out["content_url"] = detail.ContentURL
	}
	if len(detail.Manifest.Permissions) > 0 {
		out["permissions"] = detail.Manifest.Permissions
	}
	return c.OK(out)
}

func (s *Server) publicQuery(c *Ctx) error  { return s.publicCall(c, false) }
func (s *Server) publicAction(c *Ctx) error { return s.publicCall(c, true) }

func (s *Server) publicCall(c *Ctx, action bool) error {
	ctx := c.R.Context()
	if !s.Svc.Limiter.Allow(ctx, "pub:rt:"+s.clientIP(c.R), 120, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	ws, err := s.Svc.GetWorkspace(ctx, c.Param("ws"))
	if err != nil {
		return err
	}
	a, err := s.Svc.FindAppInWorkspace(ctx, core.WorkspaceID(ws.ID), c.Param("slug"))
	if err != nil {
		return &core.Error{Status: 404, Msg: "app not found"}
	}
	args, linkToken, err := c.argsWithLink()
	if err != nil {
		return err
	}
	// The capability-link gate must apply to direct public calls exactly as it
	// does when minting an app token; skipping it would let an anonymous caller
	// run link-gated queries and actions without a valid link.
	detail, err := s.Svc.GetApp(ctx, core.WorkspaceID(ws.ID), core.AppSlug(a.Slug))
	if err != nil {
		return err
	}
	if detail.Manifest == nil {
		return &core.Error{Status: 500, Msg: "app manifest missing"}
	}
	if detail.Manifest.Access.LinkCheck != "" {
		if err := s.Svc.CheckCapabilityLink(ctx, a.ID, detail.Manifest.Access.LinkCheck, linkToken); err != nil {
			return err
		}
	}
	id := core.AnonymousIdentity()
	if linkToken != "" {
		id.LinkToken = linkToken
	}
	var res *core.Result
	if action {
		res, err = s.Svc.RunAction(ctx, a.ID, c.Param("id"), args, id, nil)
	} else {
		res, err = s.Svc.RunQuery(ctx, a.ID, c.Param("id"), args, id)
	}
	if err != nil {
		return err
	}
	return c.OK(res)
}

func (s *Server) runtimeIdentity(c *Ctx, wsID string) (*core.Identity, error) {
	if c.P.UserID == "" {
		return core.AnonymousIdentity(), nil
	}
	u, err := s.Svc.GetUser(c.R.Context(), c.P.UserID)
	if err != nil {
		return nil, err
	}
	if u.Kind == "" {
		u.Kind = "internal"
	}
	return s.Svc.LoadIdentityForUser(c.R.Context(), u, wsID)
}

func (s *Server) ensureAppRuntimeAccess(c *Ctx, a *core.AppRef, action bool) error {
	if c.External {
		return nil // RunQuery/RunAction enforce manifest + audience
	}
	// A service token has no user, so there is no identity for RLS or {{user.*}}.
	if c.P.Kind == "service" {
		return &core.Error{Status: 403, Msg: "service tokens cannot run app queries or actions"}
	}
	u, err := s.Svc.GetUser(c.R.Context(), c.P.UserID)
	if err != nil {
		return err
	}
	if u.Kind == "external" {
		return nil
	}
	return s.appAccess(c.R.Context(), c.P.UserID, a, action, c.Perms)
}
