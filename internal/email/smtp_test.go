package email_test

import (
	"context"
	"errors"
	"testing"

	"github.com/meadow-platform/meadow/internal/email"
	"github.com/meadow-platform/meadow/internal/email/smtptest"
)

func TestSMTPTLSRequired(t *testing.T) {
	s := &email.SMTP{InsecureSkipVerify: true}
	_, err := s.Send(context.Background(), email.Envelope{Host: "h", Port: 25, TLSMode: "none", From: "a@b.test", To: []string{"c@d.test"}}, []byte("raw"))
	if err == nil {
		t.Fatal("expected tls requirement")
	}
}

func TestSMTPSendStartTLS(t *testing.T) {
	srv := &smtptest.Server{TLSMode: "starttls"}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	_, port := smtptest.HostPort(srv.Addr)
	s := &email.SMTP{InsecureSkipVerify: true}
	msg := email.Message{From: "sender@example.com", To: []string{"rcpt@example.com"}, Subject: "hi", Text: "body", MessageID: "<t@t>"}
	raw, _ := email.Build(msg)
	_, err := s.Send(context.Background(), email.Envelope{
		Host: "localhost", Port: port, TLSMode: "starttls", From: msg.From, To: msg.To,
	}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if srv.MessageCount() != 1 {
		t.Fatalf("messages %d", srv.MessageCount())
	}
}

func TestSMTPPermanentError(t *testing.T) {
	srv := &smtptest.Server{TLSMode: "starttls", RequireAuth: true, User: "u", Pass: "p"}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	host, port := smtptest.HostPort(srv.Addr)
	s := &email.SMTP{InsecureSkipVerify: true}
	raw, _ := email.Build(email.Message{From: "a@b.test", To: []string{"c@d.test"}, Subject: "s", Text: "t", MessageID: "<x@y>"})
	_ = host
	_, err := s.Send(context.Background(), email.Envelope{
		Host: "localhost", Port: port, TLSMode: "starttls", Username: "wrong", Password: "nope", From: "a@b.test", To: []string{"c@d.test"},
	}, raw)
	if err == nil {
		t.Fatal("expected auth error")
	}
	var pe *email.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("want permanent, got %T %v", err, err)
	}
}

func TestSMTPRejectsEmptyEnvelope(t *testing.T) {
	s := &email.SMTP{InsecureSkipVerify: true}
	_, err := s.Send(context.Background(), email.Envelope{Host: "h", Port: 25, TLSMode: "starttls", From: "a@b.test"}, []byte("raw"))
	var pe *email.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("want permanent error, got %v", err)
	}
}
