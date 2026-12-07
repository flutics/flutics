package email

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// Mailgun sends a prepared RFC 5322 message through the Mailgun-compatible
// messages.mime HTTP API (POST <APIURL>, basic auth "api":<APIKey>). Client's
// transport carries the egress controls, as SMTP's Dial does.
type Mailgun struct{ Client *http.Client }

func (m *Mailgun) Send(ctx context.Context, env Envelope, raw []byte) (string, error) {
	u, err := url.Parse(env.APIURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", &PermanentError{Msg: "email API URL must be https"}
	}
	if len(env.To) == 0 {
		return "", &PermanentError{Msg: "no envelope recipients"}
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, to := range env.To {
		_ = mw.WriteField("to", to)
	}
	fw, _ := mw.CreateFormFile("message", "message.mime")
	_, _ = fw.Write(raw)
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), &body)
	if err != nil {
		return "", &PermanentError{Msg: err.Error()}
	}
	req.SetBasicAuth("api", env.APIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	c := m.Client
	if c == nil {
		c = http.DefaultClient
	}
	// A redirect would send the API key to another host; treat it as a failure.
	cc := *c
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cc.Do(req)
	if err != nil {
		return "", &TemporaryError{Msg: err.Error()}
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch {
	case resp.StatusCode/100 == 2:
		return fmt.Sprintf("%d %s", resp.StatusCode, bytes.TrimSpace(msg)), nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500:
		return "", &TemporaryError{Msg: fmt.Sprintf("email API %d", resp.StatusCode)}
	default:
		return "", &PermanentError{Msg: fmt.Sprintf("email API %d: %s", resp.StatusCode, bytes.TrimSpace(msg))}
	}
}

// Router sends through the HTTP API when the envelope names one, else SMTP.
type Router struct{ SMTP, API Sender }

func (r *Router) Send(ctx context.Context, env Envelope, raw []byte) (string, error) {
	if env.APIURL != "" {
		return r.API.Send(ctx, env, raw)
	}
	return r.SMTP.Send(ctx, env, raw)
}
