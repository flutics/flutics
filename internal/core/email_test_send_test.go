package core

import (
	"context"
	"net"
	"testing"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/email/smtptest"
)

func startStrictSMTP(t *testing.T, f *fixture) *smtptest.Server {
	t.Helper()
	srv := &smtptest.Server{TLSMode: "starttls"}
	must(t, srv.Start())
	t.Cleanup(func() { srv.Close() })
	f.s.emailTestSender = &email.SMTP{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return net.Dial(network, address)
	}, InsecureSkipVerify: true}
	return srv
}

func TestInstanceEmailTestSetsEnvelopeRecipient(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	srv := startStrictSMTP(t, f)
	_, port := smtptest.HostPort(srv.Addr)
	cfg := map[string]any{"from_address": "notify@example.com", "smtp": map[string]any{"host": "localhost", "port": float64(port), "tls": "starttls"}}
	res, err := f.s.TestSetting(ctx, SettingEmail, SettingInput{Config: map[string]any{
		"from_address": cfg["from_address"], "smtp": cfg["smtp"], "test_to": "Ops <ops@example.com>",
	}})
	must(t, err)
	if !res.OK || srv.MessageCount() != 1 {
		t.Fatalf("res=%+v msgs=%d", res, srv.MessageCount())
	}
	if len(srv.Rcpts[0]) != 1 || srv.Rcpts[0][0] != "ops@example.com" {
		t.Fatalf("rcpts=%v", srv.Rcpts)
	}
	if _, err := f.s.TestInstanceEmail(ctx, cfg, "not an address", f.owner.ID); err == nil {
		t.Fatal("invalid recipient accepted")
	}
}

func TestWorkspaceEmailTestSetsEnvelopeRecipient(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	srv := startStrictSMTP(t, f)
	_, port := smtptest.HostPort(srv.Addr)
	_, err := f.s.SaveInstanceEmailSetting(ctx, map[string]any{
		"from_address": "notify@example.com",
		"smtp":         map[string]any{"host": "localhost", "port": float64(port), "tls": "starttls"},
	}, f.owner.ID)
	must(t, err)
	res, err := f.s.TestWorkspaceEmail(ctx, f.wsA.ID, "ws-test@example.com", f.owner.ID)
	must(t, err)
	if !res.OK || len(srv.Rcpts) != 1 || srv.Rcpts[0][0] != "ws-test@example.com" {
		t.Fatalf("res=%+v rcpts=%v", res, srv.Rcpts)
	}
}
