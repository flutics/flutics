package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/flutics/flutics/internal/core"
)

// adminCreatePasswordReset issues a one-time reset link for a local user.
// Password reset is an instance-wide operation: the password unlocks a login
// identity that may hold Owner/Admin authority in any workspace, so only an
// instance administrator may issue one. The target is looked up by id and does
// not have to be a member of the caller's current workspace. The raw token
// appears only in this response and is never stored or logged.
func (s *Server) adminCreatePasswordReset(c *Ctx) error {
	u, err := s.Svc.GetUser(c.R.Context(), c.Param("id"))
	if err != nil {
		return err
	}
	if u.Source != "local" && u.Source != "invite" {
		return &core.Error{Status: 409, Msg: "this user is managed by your identity provider"}
	}
	res, err := s.Svc.CreatePasswordReset(c.R.Context(), u.ID, c.P.UserID)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", c.P.UserID, "", "user.password_reset", u.Email, map[string]any{"expires_at": res.ExpiresAt, "via": "instance_admin"})
	return c.OK(res)
}

// verifyPasswordReset checks a reset token without consuming it.
func (s *Server) verifyPasswordReset(c *Ctx) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	u, err := s.Svc.PasswordResetUser(c.R.Context(), in.Token)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"valid": true, "email": u.Email})
}

// resetPassword consumes a reset token, sets the new password and signs the
// user out everywhere.
func (s *Server) resetPassword(c *Ctx) error {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	u, err := s.Svc.ResetPassword(c.R.Context(), in.Token, in.Password)
	if err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), "", u.ID, "", "user.password_set", u.Email, map[string]any{"via": "reset_link"})
	return c.OK(map[string]any{"ok": true})
}

// requestPasswordReset emails a reset link when the address belongs to a local
// user. The answer is the same either way, and the work runs after it so the
// response time does not show whether the address exists.
func (s *Server) requestPasswordReset(c *Ctx) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := context.WithoutCancel(c.R.Context())
	acceptLanguage := c.R.Header.Get("Accept-Language")
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.ErrorContext(ctx, "password reset request panicked", "panic", r)
			}
		}()
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		s.Svc.RequestPasswordReset(ctx, in.Email, acceptLanguage)
	}()
	return c.OK(map[string]any{"ok": true})
}
