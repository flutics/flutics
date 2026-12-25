package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/events"
)

// defaultWebhookTimeout is the call_webhook client timeout when the action
// does not set limits.timeout. Data actions use a shorter statement timeout.
const defaultWebhookTimeout = 10 * time.Second

const defaultWebhookMaxBody = 5 << 20

const maxWebhookMaxBody = 32 << 20

// ponytail: five hops, each re-checked. Not a general proxy.
const maxWebhookRedirects = 5

type webhookResult struct {
	Status      int
	ContentType string
	Body        any
}

func (s *Service) webhookMaxBody() int {
	n := s.Cfg.WebhookMaxBody
	if n <= 0 {
		return defaultWebhookMaxBody
	}
	if n > maxWebhookMaxBody {
		return maxWebhookMaxBody
	}
	return n
}

// GuardedHTTPClient returns an HTTP client whose dialer refuses blocked
// addresses (private, loopback, link-local, multicast, CGNAT) unless they are
// explicitly allowlisted at instance scope. It is used for OIDC SSO discovery
// and token exchange so a workspace-configured issuer cannot reach internal
// hosts, matching the webhook, Snowflake, email and CIMD clients.
func (s *Service) GuardedHTTPClient(ctx context.Context, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultWebhookTimeout
	}
	dialPatterns, _ := s.dialPermitPatterns(ctx)
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := lookupWebhookIPs(ctx, host)
			if err != nil {
				return nil, err
			}
			ip, err := chooseDialIP(ips, dialPatterns)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func (s *Service) webhookPermit(ctx context.Context, wsID string) (func(*url.URL) error, []string, error) {
	wh, err := s.effectiveAllowPatterns(ctx, wsID, allowWebhook)
	if err != nil {
		return nil, nil, err
	}
	eg, err := s.effectiveAllowPatterns(ctx, wsID, allowEgress)
	if err != nil {
		return nil, nil, err
	}
	dial, err := s.dialPermitPatterns(ctx)
	if err != nil {
		return nil, nil, err
	}
	permit := func(u *url.URL) error {
		if u == nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return errf(400, "invalid webhook URL")
		}
		if !allowMatch(wh, u) {
			return errf(403, "webhook host %s is not in the webhook allowlist", u.Hostname())
		}
		if len(eg) > 0 && !allowMatch(eg, u) {
			return errf(403, "webhook host %s is not in the egress allowlist", u.Hostname())
		}
		return nil
	}
	return permit, dial, nil
}

func newWebhookHTTPClient(timeout time.Duration, permit func(*url.URL) error, patterns []string, manifestHeaders map[string]string) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		Proxy: nil, // env proxies would skip the IP check
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := lookupWebhookIPs(ctx, host)
			if err != nil {
				return nil, err
			}
			ip, err := chooseDialIP(ips, patterns)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxWebhookRedirects {
				return errf(502, "webhook stopped after 5 redirects")
			}
			if err := permit(req.URL); err != nil {
				return err
			}
			if len(via) > 0 && !strings.EqualFold(via[0].URL.Hostname(), req.URL.Hostname()) {
				stripCrossHostHeaders(req, manifestHeaders)
			}
			return nil
		},
	}
}

// stripCrossHostHeaders drops manifest headers and Flutics signing headers
// when a redirect leaves the original host.
func stripCrossHostHeaders(req *http.Request, manifest map[string]string) {
	for k := range manifest {
		req.Header.Del(k)
	}
	req.Header.Del(auth.SignatureHeader)
	req.Header.Del("Flutics-Delivery")
	req.Header.Del("Flutics-App")
	req.Header.Del("Flutics-Action")
	req.Header.Del("Flutics-Correlation")
}

func lookupWebhookIPs(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{canonicalIP(ip)}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, strings.TrimSuffix(host, "."))
	if err != nil {
		return nil, errf(502, "webhook host %s did not resolve", host)
	}
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if c := canonicalIP(a.IP); c != nil {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, errf(502, "webhook host %s did not resolve", host)
	}
	return out, nil
}

func (s *Service) doWebhook(ctx context.Context, wsID, method string, u *url.URL, headers map[string]string, payload []byte, signName, signPlain, appSlug, actionID, correlationID string, timeout time.Duration, readBody bool) (*webhookResult, error) {
	if timeout <= 0 {
		timeout = defaultWebhookTimeout
	}
	permit, patterns, err := s.webhookPermit(ctx, wsID)
	if err != nil {
		return nil, err
	}
	if err := permit(u); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if len(payload) > 0 {
		body = bytes.NewReader(payload)
	}
	method = strings.ToUpper(orDefault(method, "POST"))
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "Flutics-Webhooks/1")
	req.Header.Set("Flutics-Delivery", events.NewID())
	if appSlug != "" {
		req.Header.Set("Flutics-App", appSlug)
	}
	if actionID != "" {
		req.Header.Set("Flutics-Action", actionID)
	}
	if correlationID != "" {
		req.Header.Set("Flutics-Correlation", correlationID)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if signPlain != "" {
		req.Header.Set(auth.SignatureHeader, auth.SignWebhookOverlap([]string{signPlain}, time.Now().Unix(), payload))
	} else if secs := config.WebhookSigningSecrets(signName, s.Cfg); len(secs) > 0 {
		req.Header.Set(auth.SignatureHeader, auth.SignWebhookOverlap(secs, time.Now().Unix(), payload))
	}
	client := newWebhookHTTPClient(timeout, permit, patterns, headers)
	resp, err := client.Do(req)
	if err != nil {
		if e, ok := AsError(err); ok {
			return nil, e
		}
		return nil, webhookTransportErr(err)
	}
	defer resp.Body.Close()
	if !readBody {
		return &webhookResult{Status: resp.StatusCode}, nil
	}
	parsed, ct, err := readWebhookBody(resp, s.webhookMaxBody())
	if err != nil {
		return nil, err
	}
	return &webhookResult{Status: resp.StatusCode, ContentType: ct, Body: parsed}, nil
}

func readWebhookBody(resp *http.Response, max int) (any, string, error) {
	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	if err != nil {
		return nil, ct, errf(502, "webhook response could not be read")
	}
	if len(b) > max {
		return nil, ct, errf(502, "webhook response exceeds %d bytes", max)
	}
	if len(b) == 0 {
		return nil, ct, nil
	}
	if isJSONContentType(ct) {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, ct, errf(502, "webhook response is not valid JSON")
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, ct, errf(502, "webhook response is not valid JSON")
		}
		return v, ct, nil
	}
	if !utf8.Valid(b) {
		return nil, ct, errf(502, "webhook response is not UTF-8 text")
	}
	return string(b), ct, nil
}

func isJSONContentType(ct string) bool {
	if ct == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return media == "application/json" || strings.HasSuffix(media, "+json")
}

// renderWebhookURL substitutes {{args.name}} (and user/app fields) into a URL.
// Each slash-separated segment is path-escaped; "." and ".." segments are
// rejected. A {{secret:name}} marker is left for delivery, where it resolves
// from the app's declared workspace vault secret.
func renderWebhookURL(raw string, vals map[string]string) (string, error) {
	var rerr error
	out := tmplRe.ReplaceAllStringFunc(raw, func(m string) string {
		if rerr != nil {
			return ""
		}
		k := tmplRe.FindStringSubmatch(m)[1]
		if name, ok := strings.CutPrefix(k, "secret:"); ok {
			_ = name
			return m // resolved at delivery time
		}
		v, ok := vals[k]
		if !ok || v == "" {
			rerr = errf(400, "webhook URL argument %q is required", k)
			return ""
		}
		esc, err := escapeWebhookPathArg(v)
		if err != nil {
			rerr = errf(400, "webhook URL argument %q is not a safe path", k)
			return ""
		}
		return esc
	})
	if rerr != nil {
		return "", rerr
	}
	return out, nil
}

func escapeWebhookPathArg(v string) (string, error) {
	if v == "" || strings.ContainsAny(v, "\\\r\n\x00%") {
		return "", errf(400, "invalid webhook URL argument")
	}
	parts := strings.Split(v, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", errf(400, "invalid webhook URL argument")
		}
		parts[i] = escapeWebhookSegment(p)
	}
	return strings.Join(parts, "/"), nil
}

// escapeWebhookSegment percent-encodes everything outside RFC 3986 unreserved
// characters, so @ ? # & = cannot move the host, query, or userinfo.
func escapeWebhookSegment(p string) string {
	var b strings.Builder
	for _, r := range p {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.' || r == '_' || r == '~' {
			b.WriteRune(r)
			continue
		}
		var buf [utf8.UTFMax]byte
		n := utf8.EncodeRune(buf[:], r)
		for _, c := range buf[:n] {
			b.WriteByte('%')
			const hex = "0123456789ABCDEF"
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		}
	}
	return b.String()
}

func webhookTransportErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		cause := ue.Err
		if cause == nil {
			cause = err
		}
		if ue.URL != "" {
			if u, e := url.Parse(ue.URL); e == nil && u.Scheme != "" && u.Host != "" {
				return errf(502, "webhook failed (%s://%s): %v", u.Scheme, u.Host, cause)
			}
		}
		return errf(502, "webhook failed: %v", cause)
	}
	return errf(502, "webhook failed: %v", err)
}
