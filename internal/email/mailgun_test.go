package email_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/email"
)

func TestMailgunSend(t *testing.T) {
	var user, pass, to, msg string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		_ = r.ParseMultipartForm(1 << 20)
		to = r.MultipartForm.Value["to"][0]
		f, _ := r.MultipartForm.File["message"][0].Open()
		b := make([]byte, 16)
		n, _ := f.Read(b)
		msg = string(b[:n])
		w.WriteHeader(200)
	}))
	defer srv.Close()
	m := &email.Mailgun{Client: srv.Client()}
	env := email.Envelope{APIURL: srv.URL, APIKey: "k", To: []string{"a@b.test"}}
	if _, err := m.Send(context.Background(), env, []byte("raw message")); err != nil {
		t.Fatal(err)
	}
	if user != "api" || pass != "k" || to != "a@b.test" || msg != "raw message" {
		t.Fatalf("got %q %q %q %q", user, pass, to, msg)
	}
	if _, err := m.Send(context.Background(), email.Envelope{APIURL: "http://x.test", To: env.To}, nil); !isPermanent(err) {
		t.Fatalf("http URL must be a permanent error, got %v", err)
	}
}

func TestMailgunStatusClasses(t *testing.T) {
	for code, permanent := range map[int]bool{400: true, 401: true, 429: false, 500: false} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		_, err := (&email.Mailgun{Client: srv.Client()}).Send(context.Background(), email.Envelope{APIURL: srv.URL, To: []string{"a@b.test"}}, nil)
		srv.Close()
		if err == nil || isPermanent(err) != permanent {
			t.Fatalf("status %d: err=%v permanent=%v", code, err, permanent)
		}
	}
}

func isPermanent(err error) bool {
	var p *email.PermanentError
	return errors.As(err, &p)
}
