package email

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// Envelope is SMTP routing metadata.
type Envelope struct {
	Host     string
	Port     int
	TLSMode  string // starttls | implicit | none
	Username string
	Password string
	From     string
	To       []string
	// APIURL and APIKey select the HTTP provider (Mailgun) instead of SMTP.
	APIURL string
	APIKey string
}

// PermanentError should not be retried.
type PermanentError struct{ Msg string }

func (e *PermanentError) Error() string { return e.Msg }

// TemporaryError should be retried.
type TemporaryError struct{ Msg string }

func (e *TemporaryError) Error() string { return e.Msg }

// DialFunc dials host:port with Flutics egress controls.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// SMTP sends raw messages via net/smtp.
type SMTP struct {
	Dial               DialFunc
	InsecureSkipVerify bool // ponytail: set only in tests against smtptest
}

// Send transmits raw RFC 5322 bytes.
func (s *SMTP) Send(ctx context.Context, env Envelope, raw []byte) (string, error) {
	if env.TLSMode != "starttls" && env.TLSMode != "implicit" {
		return "", &PermanentError{Msg: "TLS is required (starttls or implicit)"}
	}
	if len(env.To) == 0 {
		return "", &PermanentError{Msg: "no envelope recipients"}
	}
	addr := fmt.Sprintf("%s:%d", env.Host, env.Port)
	var conn net.Conn
	var err error
	if s.Dial != nil {
		conn, err = s.Dial(ctx, "tcp", addr)
	} else {
		d := net.Dialer{Timeout: 10 * time.Second}
		conn, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return "", &TemporaryError{Msg: err.Error()}
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(60 * time.Second)
	}
	conn.SetDeadline(deadline)

	if env.TLSMode == "implicit" {
		conn = tls.Client(conn, &tls.Config{ServerName: env.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: s.InsecureSkipVerify})
	}
	client, err := smtp.NewClient(conn, env.Host)
	if err != nil {
		return "", classifySMTPErr(err)
	}
	defer client.Close()
	if env.TLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return "", &PermanentError{Msg: "STARTTLS unavailable"}
		}
		if err := client.StartTLS(&tls.Config{ServerName: env.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: s.InsecureSkipVerify}); err != nil {
			return "", classifySMTPErr(err)
		}
	}
	if env.Username != "" {
		auth := smtp.PlainAuth("", env.Username, env.Password, env.Host)
		if err := client.Auth(auth); err != nil {
			return "", classifySMTPErr(err)
		}
	}
	if err := client.Mail(env.From); err != nil {
		return "", classifySMTPErr(err)
	}
	for _, rcpt := range env.To {
		if err := client.Rcpt(rcpt); err != nil {
			return "", classifySMTPErr(err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return "", classifySMTPErr(err)
	}
	if _, err := w.Write(raw); err != nil {
		return "", classifySMTPErr(err)
	}
	if err := w.Close(); err != nil {
		return "", classifySMTPErr(err)
	}
	if err := client.Quit(); err != nil {
		return "", classifySMTPErr(err)
	}
	return "250 ok", nil
}

func classifySMTPErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "550") || strings.Contains(msg, "551") || strings.Contains(msg, "553") ||
		strings.Contains(msg, "554") || strings.Contains(msg, "535") {
		return &PermanentError{Msg: msg}
	}
	var perm *PermanentError
	var temp *TemporaryError
	if errors.As(err, &perm) || errors.As(err, &temp) {
		return err
	}
	return &TemporaryError{Msg: msg}
}

// Sender sends MIME messages.
type Sender interface {
	Send(ctx context.Context, env Envelope, raw []byte) (resp string, err error)
}
