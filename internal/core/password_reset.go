package core

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/events"
	"github.com/jackc/pgx/v5"
)

// PasswordResetTTL is how long an admin-issued reset link stays valid.
const PasswordResetTTL = 60 * time.Minute

// PasswordReset is the one-time result of issuing a reset link. URL carries the
// raw token and is returned to the administrator only once.
type PasswordReset struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// errInvalidReset is deliberately generic: it never reveals whether the token,
// the user, or the account exists.
var errInvalidReset = errf(400, "invalid or expired link")

// canResetPassword reports whether a user signs in with a Flutics-managed
// password. SCIM, SSO and Google directory users are managed by the IdP.
func canResetPassword(u *User) bool {
	return u.Source == "local" || u.Source == "invite"
}

// CreatePasswordReset issues a single-use reset token, invalidating any earlier
// unused token for the same user. Only the token hash is stored.
func (s *Service) CreatePasswordReset(ctx context.Context, userID, actorID string) (*PasswordReset, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !canResetPassword(u) {
		return nil, errf(409, "this user is managed by your identity provider")
	}
	raw, err := auth.NewURLToken(32)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(PasswordResetTTL)
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Serialize issuance per user so two admins cannot race the one-live-token
	// index into a unique violation.
	var locked string
	if err := tx.QueryRow(ctx, `select id from flutics.users where id = $1 for update`, userID).Scan(&locked); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update flutics.password_resets set used_at = now() where user_id = $1 and used_at is null`, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `insert into flutics.password_resets(org_id, user_id, token_hash, expires_at, created_by)
		values ((select u.org_id from flutics.users u where u.id = $1),$1,$2,$3,$4)`,
		userID, auth.HashToken(raw), expires, nullable(actorID)); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &PasswordReset{URL: strings.TrimRight(s.Cfg.PublicURL, "/") + "/reset-password?token=" + raw, ExpiresAt: expires}, nil
}

// RequestPasswordReset emails a reset link to a local, active user. It returns
// nothing about the outcome: an unknown address, an IdP-managed user, a
// rate-limited address and an instance without mail all look the same to the
// caller, who is not signed in. Two requests per address per hour; the page
// route adds the per-IP limit.
func (s *Service) RequestPasswordReset(ctx context.Context, address string, acceptLanguage ...string) {
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" || len(address) > 254 || s.Cfg.Cell.Mode {
		return
	}
	if !s.Cfg.DisableRateLimit && !s.Limiter.AllowStrict(ctx, "pwreset:"+address, 2, time.Hour) {
		return
	}
	u, err := s.FindUserByEmail(ctx, address)
	if err != nil {
		if !noRows(err) && !errors.Is(err, ErrNotFound) {
			slog.ErrorContext(ctx, "password reset request", "err", err)
		}
		return
	}
	if !canResetPassword(u) || u.Status != "active" {
		return
	}
	// The outbox is workspace-scoped; use the user's oldest workspace.
	var wsID string
	if err := s.DB.QueryRow(ctx, `select workspace_id from flutics.workspace_members where user_id = $1
		order by created_at limit 1`, u.ID).Scan(&wsID); err != nil {
		return
	}
	from, err := s.defaultFromAddress(ctx, wsID)
	if err != nil {
		return // mail is not configured
	}
	// An unauthenticated request must not replace a link an administrator
	// handed out (one live link per user).
	var adminLink bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.password_resets
		where user_id = $1 and used_at is null and expires_at > now() and created_by is not null)`, u.ID).Scan(&adminLink); err != nil || adminLink {
		return
	}
	res, err := s.CreatePasswordReset(ctx, u.ID, "")
	if err != nil {
		slog.ErrorContext(ctx, "password reset request", "err", err)
		return
	}
	header := ""
	if len(acceptLanguage) > 0 {
		header = acceptLanguage[0]
	}
	locale := ResolveLocale(s.GetPrefs(ctx, u.ID).Locale, header)
	emailText := emailStrings(locale)
	text := emailText.resetText + res.URL + emailText.resetAfter
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "password reset request", "err", err)
		return
	}
	defer tx.Rollback(ctx)
	// Counts against the workspace's daily mail quota like any other mail.
	if err := s.checkEmailDailyQuota(ctx, tx, wsID, 1); err != nil {
		return
	}
	if _, err := tx.Exec(ctx, `insert into flutics.email_outbox(org_id, workspace_id, app_slug, action_id, idempotency_key,
		from_addr, to_addrs, subject, text_body, message_id, created_by)
		values ($1,$2,'','password.reset',$3,$4,$5,$6,$7,$8,$9)`,
		u.OrgID, wsID, "pwreset:"+events.NewID(), from, []string{strings.ToLower(u.Email)}, emailText.resetSubject, text,
		"<"+events.NewID()+"@flutics>", u.ID); err != nil {
		slog.ErrorContext(ctx, "password reset request", "err", err)
		return
	}
	cluster.Notify(ctx, tx, cluster.ChanEmail, "")
	if err := tx.Commit(ctx); err != nil {
		slog.ErrorContext(ctx, "password reset request", "err", err)
		return
	}
	s.Audit(ctx, "", "", "", "user.password_reset", u.Email, map[string]any{"via": "self_service"})
}

// PasswordResetUser resolves a live reset token to its user. The error is
// generic so callers cannot probe for accounts.
func (s *Service) PasswordResetUser(ctx context.Context, raw string) (*User, error) {
	var userID string
	err := s.DB.QueryRow(ctx, `select user_id from flutics.password_resets
		where token_hash = $1 and used_at is null and expires_at > now()`, auth.HashToken(strings.TrimSpace(raw))).Scan(&userID)
	if noRows(err) {
		return nil, errInvalidReset
	}
	if err != nil {
		return nil, err
	}
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, errInvalidReset
	}
	return u, nil
}

// ResetPassword consumes a reset token, sets the new password and revokes every
// existing session, API token and OAuth grant for the user in one transaction.
func (s *Service) ResetPassword(ctx context.Context, raw, password string) (*User, error) {
	hash, err := auth.HashPassword(ctx, password)
	if err != nil {
		if e, ok := AuthPasswordHTTPError(err); ok {
			return nil, e
		}
		return nil, errf(400, "%v", err)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var userID string
	err = tx.QueryRow(ctx, `update flutics.password_resets set used_at = now()
		where token_hash = $1 and used_at is null and expires_at > now() returning user_id`,
		auth.HashToken(strings.TrimSpace(raw))).Scan(&userID)
	if noRows(err) {
		return nil, errInvalidReset
	}
	if err != nil {
		return nil, err
	}
	var source string
	if err := tx.QueryRow(ctx, `select source from flutics.users where id = $1 for update`, userID).Scan(&source); err != nil {
		return nil, errInvalidReset
	}
	if source != "local" && source != "invite" {
		return nil, errInvalidReset
	}
	if _, err := tx.Exec(ctx, `update flutics.users set password_hash = $2 where id = $1`, userID, hash); err != nil {
		return nil, err
	}
	if err := s.revokeUserAccessTx(ctx, tx, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

// RevokeUserAccess deletes sessions and revokes API tokens and OAuth grants.
func (s *Service) RevokeUserAccess(ctx context.Context, userID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.revokeUserAccessTx(ctx, tx, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Service) revokeUserAccessTx(ctx context.Context, tx pgx.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `delete from flutics.sessions where user_id = $1`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.api_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.oauth_grants set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID)
	return err
}
