package server

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
)

const uploadMultipartSlack = 256 << 10 // multipart boundaries and fields

func (s *Server) rtUpload(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil || c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	if err := s.ensureRTApp(ctx, a); err != nil {
		return err
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	actionID := strings.TrimSpace(c.R.URL.Query().Get("action"))
	field := strings.TrimSpace(c.R.URL.Query().Get("field"))
	if actionID == "" || field == "" {
		return &core.Error{Status: 400, Msg: "action and field query parameters are required"}
	}
	policy, err := s.Svc.UploadPolicyFor(ctx, a.ID, actionID, field, id)
	if err != nil {
		return err
	}
	_, act, err := s.Svc.FileArgForApp(ctx, a.ID, actionID, field)
	if err != nil {
		return err
	}
	if id.Kind == "anonymous" && !act.AllowAnonymous {
		return &core.Error{Status: 403, Msg: "anonymous uploads not allowed for this action"}
	}
	ip := s.clientIP(c.R)
	if !s.Svc.Limiter.Allow(ctx, "upload:ip:"+ip, 30, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	if id.LinkToken != "" {
		lk := hex.EncodeToString(auth.HashToken(id.LinkToken))
		if !s.Svc.Limiter.Allow(ctx, "upload:link:"+lk, 60, time.Minute) {
			return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
		}
	}
	maxBody := int64(policy.MaxBytes) + uploadMultipartSlack
	if maxBody <= uploadMultipartSlack {
		maxBody = int64(core.DefaultUploadMax()) + uploadMultipartSlack
	}
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, maxBody)
	if err := c.R.ParseMultipartForm(maxBody); err != nil {
		return &core.Error{Status: 400, Msg: "invalid or too large upload"}
	}
	fh, hdr, err := c.R.FormFile("file")
	if err != nil {
		return &core.Error{Status: 400, Msg: "file is required"}
	}
	defer fh.Close()
	ct := hdr.Header.Get("Content-Type")
	filename := hdr.Filename
	uploadID, err := s.Svc.StageUpload(ctx, a.ID, actionID, field, filename, ct, fh, policy, id)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"id": uploadID})
}

func (s *Server) rtDeleteUpload(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil || c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	if err := s.Svc.DeleteStagedUpload(ctx, a.ID, c.Param("id"), id); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) rtFileURL(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil || c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	url, exp, err := s.Svc.SignedFileURL(ctx, a.ID, c.Param("id"), id)
	if err != nil {
		return err
	}
	full := s.Svc.PublicShellOrigin(ctx) + url
	return c.OK(map[string]any{"url": full, "expires_at": exp})
}

func (s *Server) rtFileGet(c *Ctx) error {
	uploadID := c.Param("id")
	expStr := c.R.URL.Query().Get("exp")
	sig := c.R.URL.Query().Get("sig")
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || sig == "" {
		return &core.Error{Status: 400, Msg: "invalid file URL"}
	}
	data, ct, err := s.Svc.OpenSignedUpload(c.R.Context(), uploadID, expUnix, sig)
	if err != nil {
		return err
	}
	disp := uploadFileDisposition(ct)
	c.W.Header().Set("Content-Type", ct)
	c.W.Header().Set("X-Content-Type-Options", "nosniff")
	c.W.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	c.W.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=\"%s\"", disp, uploadID))
	c.W.Header().Set("Cache-Control", "private, max-age=60")
	c.W.Write(data)
	return nil
}

func uploadFileDisposition(contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if uploadFileInlineOK(ct) {
		return "inline"
	}
	return "attachment"
}

func uploadFileInlineOK(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf", "video/mp4", "video/webm":
		return true
	}
	return strings.HasPrefix(mediaType, "audio/")
}

func (s *Server) rtIdentity(c *Ctx, wsID string) *core.Identity {
	ctx := c.R.Context()
	if c.P.UserID == "" {
		id := core.AnonymousIdentity()
		if c.P.LinkToken != "" {
			id.LinkToken = c.P.LinkToken
		}
		return id
	}
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return core.AnonymousIdentity()
	}
	id, err := s.Svc.LoadIdentityForUser(ctx, u, wsID)
	if err != nil {
		return core.AnonymousIdentity()
	}
	return id
}

func (s *Server) ensureRTApp(ctx context.Context, a *core.AppRef) error {
	if a.Kind != "app" {
		return &core.Error{Status: 400, Msg: "not an app"}
	}
	return nil
}
