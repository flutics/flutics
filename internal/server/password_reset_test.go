package server

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
)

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
	admin := e.login("admin")
	target := e.users["member"]
	base := "/api/v1/workspaces/ws-a"
	victim := e.login("member")
	var pat struct{ Token string }
	if st := victim.do("POST", "/api/v1/me/tokens", map[string]any{"name": "cli", "scopes": []string{"*"}}, &pat); st != 201 {
		t.Fatalf("create pat: %d", st)
	}
	if _, err := e.svc.DB.Exec(ctx, `insert into meadow.oauth_clients(id, name) values ('test-client', 'test') on conflict do nothing`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.DB.Exec(ctx, `insert into meadow.oauth_grants(user_id, client_id, scopes) values ($1, 'test-client', '{apps:read}')`, target.ID); err != nil {
		t.Fatal(err)
	}

	var issued core.PasswordReset
	if st := admin.do("POST", base+"/users/"+target.ID+"/password-reset", nil, &issued); st != 200 {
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
	if err := e.svc.DB.QueryRow(ctx, `select token_hash from meadow.password_resets where user_id = $1`, target.ID).Scan(&hash); err != nil {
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
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from meadow.oauth_grants where user_id = $1 and revoked_at is null`, target.ID).Scan(&grants); err != nil {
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
		if err := e.svc.DB.QueryRow(ctx, `select count(*), coalesce(max(details::text), '') from meadow.audit_events where action = $1 and target_id = $2`, action, target.Email).Scan(&n, &details); err != nil {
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

func TestPasswordResetRequiresUsersUpdate(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	target := e.users["viewer"]
	if st := member.do("POST", "/api/v1/workspaces/ws-a/users/"+target.ID+"/password-reset", nil, nil); st != 403 {
		t.Fatalf("non-admin reset: want 403, got %d", st)
	}
}

func TestPasswordResetRejectsIdentityProviderUsers(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	for _, source := range []string{"sso", "scim", "google"} {
		u, err := e.svc.CreateUser(ctx, e.org, source+"-user@t.test", source+" user", "", source, nil)
		must(t, err)
		must(t, e.svc.AddMember(ctx, e.wsA.ID, u.ID, source))
		if st := admin.do("POST", "/api/v1/workspaces/ws-a/users/"+u.ID+"/password-reset", nil, nil); st != 409 {
			t.Fatalf("%s user reset: want 409, got %d", source, st)
		}
	}
}

func TestPasswordResetTokenExpiryAndInvalidation(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	target := e.users["member"]
	base := "/api/v1/workspaces/ws-a/users/" + target.ID + "/password-reset"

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
	if _, err := e.svc.DB.Exec(ctx, `update meadow.password_resets set expires_at = now() - interval '1 minute' where user_id = $1`, target.ID); err != nil {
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

	admin := e.login("admin")
	target := e.users["member"]
	var issued core.PasswordReset
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/users/"+target.ID+"/password-reset", nil, &issued); st != 200 {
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
