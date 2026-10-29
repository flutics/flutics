package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

func TestSnowflakeOAuthTokenSingleflight(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f := setup(t)
	ctx := context.Background()
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	c := f.s.snowflakeOAuthClient(f.wsA.ID)
	cache := &snowflake.AccessTokenCache{}
	key := snowflake.OAuthCacheKey("u1", "c1")
	loadRefresh := func(ctx context.Context) (string, error) { return "refresh-mock", nil }
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			oauth := &snowflake.OAuthUserAuth{
				Account: "acct", ClientID: "c", ClientSecret: "s", Client: c,
				Cache: cache, CacheKey: key, LoadRefresh: loadRefresh,
			}
			_, _, errs[i] = oauth.Header(ctx)
		}(i)
	}
	wg.Wait()
	if mock.TokenRefreshHits.Load() != 1 {
		t.Fatalf("token calls=%d want 1", mock.TokenRefreshHits.Load())
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
}

func TestSnowflakeOAuthInvalidGrantDeletesToken(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f := setup(t)
	ctx := context.Background()
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	in := ConnectionInput{Name: "og", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := f.s.CreateConnection(ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	must(t, f.s.putUserRefreshToken(ctx, f.owner.ID, c.ID, "bad-grant", f.owner.ID))
	var secretName string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id=$1`, c.ID).Scan(&secretName))
	g := &sfGrant{ConnectionID: c.ID, Account: "acct", AuthMethod: "oauth_user", OAuthClientID: "c", OAuthSecretName: secretName, DefaultRole: "R", DefaultWarehouse: "WH"}
	auth, err := f.s.snowflakeAuth(ctx, f.wsA.ID, g, &Identity{UserID: f.owner.ID, Kind: "internal"})
	must(t, err)
	oauth, ok := auth.(*snowflake.OAuthUserAuth)
	if !ok {
		t.Fatal("expected OAuthUserAuth")
	}
	_, _, err = oauth.Header(ctx)
	if err == nil {
		t.Fatal("expected error")
	}
	e := mapSnowflakeExecErr(err)
	var apiErr *Error
	if !errors.As(e, &apiErr) || apiErr.Code != "snowflake_auth_required" {
		t.Fatalf("got %v", e)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.snowflake_user_oauth where user_id=$1 and connection_id=$2`, f.owner.ID, c.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("token rows=%d", n)
	}
}

func TestSnowflakeOAuthUnavailable(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f := setup(t)
	ctx := context.Background()
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	in := ConnectionInput{Name: "ou", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := f.s.CreateConnection(ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	must(t, f.s.putUserRefreshToken(ctx, f.owner.ID, c.ID, "server-error", f.owner.ID))
	var secretName string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id=$1`, c.ID).Scan(&secretName))
	g := &sfGrant{ConnectionID: c.ID, Account: "acct", AuthMethod: "oauth_user", OAuthClientID: "c", OAuthSecretName: secretName, DefaultRole: "R", DefaultWarehouse: "WH"}
	auth, err := f.s.snowflakeAuth(ctx, f.wsA.ID, g, &Identity{UserID: f.owner.ID, Kind: "internal"})
	must(t, err)
	oauth, ok := auth.(*snowflake.OAuthUserAuth)
	if !ok {
		t.Fatal("expected OAuthUserAuth")
	}
	_, _, err = oauth.Header(ctx)
	if err == nil {
		t.Fatal("expected error")
	}
	e := mapSnowflakeExecErr(err)
	var apiErr *Error
	if !errors.As(e, &apiErr) || apiErr.Code != "snowflake_unavailable" {
		t.Fatalf("got %v", e)
	}
}

func TestSnowflakeBusySemaphore(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	lim := f.s.snowflakeLimiter()
	conn := "conn-1"
	sem, err := lim.acquire(ctx, conn, 1)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := lim.acquire(ctx, conn, 1); done <- err }()
	select {
	case err := <-done:
		t.Fatalf("unexpected: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected busy")
		}
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.Code != "snowflake_busy" {
			t.Fatalf("got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout")
	}
	lim.release(sem)
}

func TestSnowflakeLimiterConcurrent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	lim := f.s.snowflakeLimiter()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem, err := lim.acquire(ctx, "race-conn", 4)
			if err != nil {
				return
			}
			lim.release(sem)
		}()
	}
	wg.Wait()
}

func TestSnowflakeTypedBinds(t *testing.T) {
	b, err := snowflakeBindArg(&manifest.Arg{Type: "boolean"}, true)
	must(t, err)
	if b.Type != "BOOLEAN" {
		t.Fatalf("%+v", b)
	}
	nilBind, err := snowflakeBindArg(&manifest.Arg{Type: "text"}, nil)
	must(t, err)
	if nilBind.Value != nil || nilBind.Type != "TEXT" {
		t.Fatalf("%+v", nilBind)
	}
}
