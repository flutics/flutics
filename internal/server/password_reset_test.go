package server

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func adminResetPath(userID string) string {
	return "/api/v1/admin/users/" + userID + "/password-reset"
}

func resetTokenFromURL(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	must(t, err)
	tok := u.Query().Get("token")
	if tok == "" {
		t.Fatalf("reset link has no token: %q", link)
	}
	return tok
}

func TestAdminPasswordResetFlow(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	target := e.users["member"]
	base := adminResetPath(target.ID)
	victim := e.login("member")
	var pat struct{ Token string }
	if st := victim.do("POST", "/api/v1/me/tokens", map[string]any{"name": "cli", "scopes": []string{"*"}}, &pat); st != 201 {
		t.Fatalf("create pat: %d", st)
	}
	if _, err := e.svc.DB.Exec(ctx, `insert into flutics.oauth_clients(id, name) values ('test-client', 'test') on conflict do nothing`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DB.Exec(ctx, `insert into flutics.oauth_grants(user_id, client_id, scopes) values ($1, 'test-client', '{apps:read}')`, target.ID); err != nil {
		t.Fatal(err)
	}

	var issued core.PasswordReset
	if st := admin.do("POST", base, nil, &issued); st != 200 {
		t.Fatalf("issue reset: %d", st)
	}
	if !strings.HasPrefix(issued.URL, e.srv.URL+"/reset-password?token=") {
		t.Fatalf("reset url: %q", issued.URL)
	}
	if time.Until(issued.ExpiresAt) < 50*time.Minute {
		t.Fatalf("reset ttl too short: %v", time.Until(issued.ExpiresAt))
	}
	tok := resetTokenFromURL(t, issued.URL)

	// Only the hash is stored.
	var hash []byte
	if err := e.svc.DB.QueryRow(ctx, `select token_hash from flutics.password_resets where user_id = $1`, target.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if len(hash) != 32 || string(hash) == tok {
		t.Fatalf("token not hashed at rest (len=%d)", len(hash))
	}

	anon := e.anon()
	var verified struct {
		Valid bool   `json:"valid"`
		Email string `json:"email"`
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": tok}, &verified); st != 200 || !verified.Valid || verified.Email != target.Email {
		t.Fatalf("verify: %d %+v", st, verified)
	}

	var ok struct {
		OK bool `json:"ok"`
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": tok, "password": "new-password-2"}, &ok); st != 200 || !ok.OK {
		t.Fatalf("reset: %d %+v", st, ok)
	}

	// Single use.
	if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": tok, "password": "another-pass-3"}, nil); st != 400 {
		t.Fatalf("reuse reset token: want 400, got %d", st)
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": tok}, nil); st != 400 {
		t.Fatalf("verify used token: want 400, got %d", st)
	}

	// Sessions, PATs and OAuth grants are revoked.
	if st := victim.do("GET", "/api/v1/me", nil, nil); st != 401 {
		t.Fatalf("old session after reset: want 401, got %d", st)
	}
	patClient := e.anon()
	patClient.bearer = pat.Token
	if st := patClient.do("GET", "/api/v1/me", nil, nil); st != 401 {
		t.Fatalf("old pat after reset: want 401, got %d", st)
	}
	var grants int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.oauth_grants where user_id = $1 and revoked_at is null`, target.ID).Scan(&grants); err != nil {
		t.Fatal(err)
	}
	if grants != 0 {
		t.Fatalf("oauth grants still live after reset: %d", grants)
	}

	// The new password signs in.
	fresh := e.anon()
	if st := fresh.do("POST", "/api/v1/auth/login", map[string]string{"email": target.Email, "password": "new-password-2"}, nil); st != 200 {
		t.Fatalf("login with new password: %d", st)
	}
	if st := fresh.do("POST", "/api/v1/auth/login", map[string]string{"email": target.Email, "password": pw}, nil); st != 401 {
		t.Fatalf("old password after reset: want 401, got %d", st)
	}

	// Audit rows exist and carry no token.
	for _, action := range []string{"user.password_reset", "user.password_set"} {
		var n int
		var details string
		if err := e.svc.DB.QueryRow(ctx, `select count(*), coalesce(max(details::text), '') from flutics.audit_events where action = $1 and target_id = $2`, action, target.Email).Scan(&n, &details); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatalf("missing audit row %s", action)
		}
		if strings.Contains(details, tok) {
			t.Fatalf("audit row %s contains the raw token", action)
		}
	}
}

func TestPasswordResetRequiresInstanceAdmin(t *testing.T) {
	e := setup(t)
	owner := e.users["owner"]   // Owner of ws-a (instance administrator)
	target := e.users["member"] // workspace-local target
	workspaceAdmin := e.login("admin")
	member := e.login("member")
	outsider := e.login("outsider") // Owner of ws-b only, a workspace admin there

	if !e.svc.IsInstanceAdmin(ctx, owner.ID) {
		t.Fatal("fixture: ws-a owner should be an instance administrator")
	}
	if e.svc.IsInstanceAdmin(ctx, e.users["outsider"].ID) {
		t.Fatal("fixture: ws-b owner must not be an instance administrator")
	}
	wsBPerms, err := rbac.Effective(ctx, e.svc.DB, e.users["outsider"].ID, e.wsB.ID)
	must(t, err)
	if !wsBPerms.Has(rbac.UsersUpdate) {
		t.Fatalf("fixture: ws-b owner should be able to manage users in ws-b: %v", wsBPerms)
	}

	// A workspace administrator cannot issue a reset, even for a target they
	// can see, because the resulting login is instance-wide.
	if st := workspaceAdmin.do("POST", adminResetPath(target.ID), nil, nil); st != 403 {
		t.Fatalf("workspace admin reset: want 403, got %d", st)
	}
	if st := member.do("POST", adminResetPath(target.ID), nil, nil); st != 403 {
		t.Fatalf("member reset: want 403, got %d", st)
	}

	// Regression: a workspace admin in another workspace cannot reset a target
	// who holds Owner authority in ws-a, even though the caller is a workspace
	// Owner (of ws-b) with users:update there.
	if st := outsider.do("POST", adminResetPath(owner.ID), nil, nil); st != 403 {
		t.Fatalf("cross-workspace admin reset of an owner: want 403, got %d", st)
	}
	var issued int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.password_resets where user_id = $1`, owner.ID).Scan(&issued); err != nil {
		t.Fatal(err)
	}
	if issued != 0 {
		t.Fatalf("denied reset still created %d token(s)", issued)
	}

	// The old workspace-scoped path is gone: no second route with weaker
	// authorization may reach the capability.
	if st := workspaceAdmin.do("POST", "/api/v1/workspaces/ws-a/users/"+target.ID+"/password-reset", nil, nil); st != 404 {
		t.Fatalf("legacy workspace reset route: want 404, got %d", st)
	}
}

func TestInstanceAdminPasswordResetAcrossWorkspaces(t *testing.T) {
	e := setup(t)
	issuer := e.users["owner"]    // instance administrator, member of ws-a only
	target := e.users["outsider"] // local account and Owner of ws-b
	admin := e.login("owner")

	if e.svc.IsMember(ctx, e.wsB.ID, issuer.ID) {
		t.Fatal("fixture: instance admin must not be a member of the target's workspace")
	}
	wsBPerms, err := rbac.Effective(ctx, e.svc.DB, target.ID, e.wsB.ID)
	must(t, err)
	if !wsBPerms.Has(rbac.UsersUpdate) || !wsBPerms.Has(rbac.WorkspacesUpdate) {
		t.Fatalf("fixture: target should hold workspace-admin authority in ws-b: %v", wsBPerms)
	}

	var issued core.PasswordReset
	if st := admin.do("POST", adminResetPath(target.ID), nil, &issued); st != 200 {
		t.Fatalf("instance admin reset across workspaces: %d", st)
	}
	tok := resetTokenFromURL(t, issued.URL)
	if st := e.anon().do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": tok}, nil); st != 200 {
		t.Fatalf("verify cross-workspace reset token: %d", st)
	}
	var createdBy string
	if err := e.svc.DB.QueryRow(ctx, `select created_by from flutics.password_resets where user_id = $1 and used_at is null`, target.ID).Scan(&createdBy); err != nil {
		t.Fatal(err)
	}
	if createdBy != issuer.ID {
		t.Fatalf("reset created_by = %q, want instance admin %q", createdBy, issuer.ID)
	}
	// The audit row is instance-scoped and never carries the raw token.
	var n int
	var details string
	if err := e.svc.DB.QueryRow(ctx, `select count(*), coalesce(max(details::text), '') from flutics.audit_events
		where action = 'user.password_reset' and target_id = $1`, target.Email).Scan(&n, &details); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("missing user.password_reset audit row")
	}
	if strings.Contains(details, tok) {
		t.Fatal("audit row contains the raw token")
	}
}

func TestPasswordResetRejectsIdentityProviderUsers(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	for _, source := range []string{"sso", "scim", "google"} {
		u, err := e.svc.CreateUser(ctx, e.org, source+"-user@t.test", source+" user", "", source, nil)
		must(t, err)
		must(t, e.svc.AddMember(ctx, e.wsA.ID, u.ID, source))
		if st := admin.do("POST", adminResetPath(u.ID), nil, nil); st != 409 {
			t.Fatalf("%s user reset: want 409, got %d", source, st)
		}
	}
	// Unknown targets are a 404, not a link.
	if st := admin.do("POST", adminResetPath("00000000-0000-0000-0000-000000000099"), nil, nil); st != 404 {
		t.Fatalf("unknown target: want 404, got %d", st)
	}
}

func TestPasswordResetTokenExpiryAndInvalidation(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	target := e.users["member"]
	base := adminResetPath(target.ID)

	var first core.PasswordReset
	if st := admin.do("POST", base, nil, &first); st != 200 {
		t.Fatalf("issue first: %d", st)
	}
	firstTok := resetTokenFromURL(t, first.URL)

	// Issuing a second link invalidates the first.
	var second core.PasswordReset
	if st := admin.do("POST", base, nil, &second); st != 200 {
		t.Fatalf("issue second: %d", st)
	}
	secondTok := resetTokenFromURL(t, second.URL)
	anon := e.anon()
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": firstTok}, nil); st != 400 {
		t.Fatalf("superseded token: want 400, got %d", st)
	}

	// Expiry is enforced.
	if _, err := e.svc.DB.Exec(ctx, `update flutics.password_resets set expires_at = now() - interval '1 minute' where user_id = $1`, target.ID); err != nil {
		t.Fatal(err)
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": secondTok}, nil); st != 400 {
		t.Fatalf("expired token: want 400, got %d", st)
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": secondTok, "password": "new-password-2"}, nil); st != 400 {
		t.Fatalf("expired reset: want 400, got %d", st)
	}
}

func TestPasswordResetGenericErrorsAndValidation(t *testing.T) {
	e := setup(t)
	anon := e.anon()
	for _, tok := range []string{"", "not-a-token", strings.Repeat("a", 43)} {
		if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": tok}, nil); st != 400 {
			t.Fatalf("verify %q: want 400, got %d", tok, st)
		}
		if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": tok, "password": "new-password-2"}, nil); st != 400 {
			t.Fatalf("reset %q: want 400, got %d", tok, st)
		}
	}

	admin := e.login("owner")
	target := e.users["member"]
	var issued core.PasswordReset
	if st := admin.do("POST", adminResetPath(target.ID), nil, &issued); st != 200 {
		t.Fatalf("issue: %d", st)
	}
	tok := resetTokenFromURL(t, issued.URL)
	if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": tok, "password": "short"}, nil); st != 400 {
		t.Fatalf("short password: want 400, got %d", st)
	}
	// A failed attempt does not consume the token.
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": tok}, nil); st != 200 {
		t.Fatalf("token after short password: want 200, got %d", st)
	}
}

// resetMails returns the password-reset mails queued for an address, oldest first.
func resetMails(t *testing.T, e *env, address string, want int) []string {
	t.Helper()
	var texts []string
	for i := 0; i < 50; i++ { // the request is handled after the response
		texts = nil
		rows, err := e.svc.DB.Query(ctx, `select text_body from flutics.email_outbox
			where action_id = 'password.reset' and $1 = any(to_addrs) order by created_at`, address)
		must(t, err)
		for rows.Next() {
			var s string
			must(t, rows.Scan(&s))
			texts = append(texts, s)
		}
		rows.Close()
		if len(texts) >= want {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return texts
}

// mailLink is the reset URL in a mail body.
func mailLink(body string) string {
	for _, f := range strings.Fields(body) {
		if strings.HasPrefix(f, "http") {
			return f
		}
	}
	return ""
}

func TestForgotPasswordFlow(t *testing.T) {
	e := setup(t)
	_, err := e.svc.DB.Exec(ctx, `insert into flutics.instance_settings (key, config) values ('email', '{"from_address":"noreply@example.test"}')
		on conflict (key) do update set config = excluded.config`)
	must(t, err)
	e.svc.Cfg.DisableRateLimit = false
	e.svc.Limiter.Disabled = false
	anon := e.anon()
	target := e.users["member"]
	request := func(address string) {
		t.Helper()
		var out struct {
			OK bool `json:"ok"`
		}
		if st := anon.do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": address}, &out); st != 200 || !out.OK {
			t.Fatalf("request %s: %d %+v", address, st, out)
		}
	}

	request(target.Email)
	mails := resetMails(t, e, target.Email, 1)
	if len(mails) != 1 || !strings.Contains(mails[0], e.srv.URL+"/reset-password?token=") {
		t.Fatalf("mails: %q", mails)
	}
	first := resetTokenFromURL(t, mailLink(mails[0]))
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": first}, nil); st != 200 {
		t.Fatalf("verify: %d", st)
	}

	// A second request replaces the link; the third in the hour is dropped.
	request(strings.ToUpper(target.Email))
	mails = resetMails(t, e, target.Email, 2)
	if len(mails) != 2 {
		t.Fatalf("second request: %d mails", len(mails))
	}
	if st := anon.do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": first}, nil); st != 400 {
		t.Fatalf("replaced link still valid: %d", st)
	}
	request(target.Email)
	time.Sleep(500 * time.Millisecond)
	if mails = resetMails(t, e, target.Email, 3); len(mails) != 2 {
		t.Fatalf("rate limit: %d mails, want 2", len(mails))
	}

	// Use the link from the latest mail.
	body := mails[1]
	tok := resetTokenFromURL(t, mailLink(body))
	if st := anon.do("POST", "/api/v1/auth/password-reset", map[string]string{"token": tok, "password": "forgot-new-pass"}, nil); st != 200 {
		t.Fatalf("reset: %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/auth/login", map[string]string{"email": target.Email, "password": "forgot-new-pass"}, nil); st != 200 {
		t.Fatalf("login with new password: %d", st)
	}

	// An unknown address gets the same answer and no mail.
	request("nobody@example.test")
	time.Sleep(500 * time.Millisecond)
	if got := resetMails(t, e, "nobody@example.test", 1); len(got) != 0 {
		t.Fatalf("mail for an unknown address: %q", got)
	}
}

func TestForgotPasswordWithoutMail(t *testing.T) {
	e := setup(t)
	_, err := e.svc.DB.Exec(ctx, `delete from flutics.instance_settings where key = 'email'`)
	must(t, err)
	target := e.users["member"]
	if st := e.anon().do("POST", "/api/v1/auth/password-reset/request", map[string]string{"email": target.Email}, nil); st != 200 {
		t.Fatalf("request without mail: %d", st)
	}
	e.svc.RequestPasswordReset(ctx, target.Email) // synchronous, so the check is not vacuous
	var live int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.password_resets where user_id = $1 and used_at is null`, target.ID).Scan(&live))
	if live != 0 || len(resetMails(t, e, target.Email, 1)) != 0 {
		t.Fatalf("unmailable request left a live token (%d) or a mail", live)
	}
}

func TestForgotPasswordKeepsAdminLink(t *testing.T) {
	e := setup(t)
	_, err := e.svc.DB.Exec(ctx, `insert into flutics.instance_settings (key, config) values ('email', '{"from_address":"noreply@example.test"}')
		on conflict (key) do update set config = excluded.config`)
	must(t, err)
	target := e.users["member"]
	var issued core.PasswordReset
	if st := e.login("owner").do("POST", adminResetPath(target.ID), nil, &issued); st != 200 {
		t.Fatalf("issue reset: %d", st)
	}
	e.svc.RequestPasswordReset(ctx, target.Email)
	if st := e.anon().do("POST", "/api/v1/auth/password-reset/verify", map[string]string{"token": resetTokenFromURL(t, issued.URL)}, nil); st != 200 {
		t.Fatalf("admin link was replaced by a self-service request: %d", st)
	}
	if got := resetMails(t, e, target.Email, 1); len(got) != 0 {
		t.Fatalf("mailed while an admin link is live: %q", got)
	}
}
