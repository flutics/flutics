package server

import (
	"github.com/meadow-platform/meadow/internal/core"
)

// createPasswordReset issues a one-time reset link for a local workspace member.
// The raw token appears only in this response and is never stored or logged.
func (s *Server) createPasswordReset(c *Ctx) error {
	u, err := s.memberParam(c)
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
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "user.password_reset", u.Email, map[string]any{"expires_at": res.ExpiresAt})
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
