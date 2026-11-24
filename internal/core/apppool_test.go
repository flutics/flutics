package core

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/db"
)

// holdSession opens one app session (the unit the pool limit governs) and
// keeps it until release is closed, so the test can saturate a limit without
// depending on query timing.
func holdSession(t *testing.T, f *fixture, appID string, alice *Identity, entered chan<- struct{}, release <-chan struct{}) error {
	t.Helper()
	rt, err := f.s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	tx, err := f.s.beginSession(ctx, rt, alice, true, 5*time.Second)
	if err != nil {
		return err
	}
	entered <- struct{}{}
	<-release
	return tx.Rollback(ctx)
}

// N concurrent app requests with a per-app limit of N: all N hold their
// session at once, the N+1th gets 503 with Retry-After instead of waiting for
// one of them to finish.
func TestPerAppLimitRejectsExtraRequest(t *testing.T) {
	f := setup(t)
	f.s.appLim = newAppPool(2, 0, int(f.s.DB.Config().MaxConns), 200*time.Millisecond)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)

	const n = 2
	entered := make(chan struct{}, n)
	release := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = holdSession(t, f, res.App.ID, alice, entered, release)
		}(i)
	}
	for i := 0; i < n; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("app sessions did not start")
		}
	}

	// The pool is saturated; one more request is refused promptly.
	t0 := time.Now()
	_, err = f.s.RunQuery(ctx, res.App.ID, "list_notes", map[string]any{}, alice)
	e, ok := AsError(err)
	if !ok || e.Status != 503 || e.Code != "pool_exhausted" || e.RetryAfter <= 0 {
		t.Fatalf("want 503 pool_exhausted with Retry-After, got %v", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("extra request waited %s instead of failing fast", d)
	}

	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
	}

	// Once they finish, the same app serves requests again.
	if _, err := f.s.RunQuery(ctx, res.App.ID, "list_notes", map[string]any{}, alice); err != nil {
		t.Fatalf("query after release: %v", err)
	}
}

// A reserved slice keeps platform traffic working while app traffic is
// saturated: with a pool of two and one connection reserved, one app session
// takes the app share and a platform query still gets a connection.
func TestReservedSliceKeepsPlatformWorking(t *testing.T) {
	f := setup(t)
	if f.s.DB.Config().MaxConns < 2 {
		t.Skip("pool too small for the reservation test")
	}
	small, err := db.OpenWith(ctx, f.s.DB.Config().ConnString(), db.Options{MaxConns: 2, OrgIsolation: true})
	must(t, err)
	t.Cleanup(small.Close)
	f.s.DB = small
	f.s.appLim = newAppPool(1, 1, 2, 150*time.Millisecond)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)

	entered := make(chan struct{}, 1)
	var heldWG sync.WaitGroup
	heldWG.Add(1)
	var heldErr error
	release := make(chan struct{})
	go func() {
		defer heldWG.Done()
		heldErr = holdSession(t, f, res.App.ID, alice, entered, release)
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("app session did not start")
	}
	defer func() {
		close(release)
		heldWG.Wait()
		if heldErr != nil {
			t.Errorf("held session: %v", heldErr)
		}
	}()

	// Platform traffic is not subject to the app limit, so it still runs.
	var one int
	if err := f.s.DB.QueryRow(ctx, `select 1`).Scan(&one); err != nil {
		t.Fatalf("platform query blocked by app traffic: %v", err)
	}
	if one != 1 {
		t.Fatalf("platform query returned %d", one)
	}

	// A second app session is refused instead of eating the reserved connection.
	t0 := time.Now()
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	_, err = f.s.beginSession(ctx, rt, alice, true, 5*time.Second)
	if e, ok := AsError(err); !ok || e.Status != 503 || e.RetryAfter <= 0 {
		t.Fatalf("want 503 with Retry-After, got %v", err)
	}
	if d := time.Since(t0); d > time.Second {
		t.Fatalf("app session waited %s for a slot", d)
	}
}

func TestAppPoolDisabledWithoutKnobs(t *testing.T) {
	p := newAppPool(0, 0, 20, 0)
	if p.enabled() {
		t.Fatal("zero knobs must disable the limiter")
	}
	release, err := p.acquire(context.Background(), "app")
	if err != nil {
		t.Fatal(err)
	}
	release()
}
