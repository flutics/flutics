package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRenderWebhookURLEscapesSegments(t *testing.T) {
	got, err := renderWebhookURL(
		"https://resultados.tse.jus.br/oficial/{{args.path}}",
		map[string]string{"args.path": "ele2026/544/dados/br/br-c0001-e000544-v.json"},
	)
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://resultados.tse.jus.br/oficial/ele2026/544/dados/br/br-c0001-e000544-v.json"
	if got != want {
		t.Fatalf("got %s", got)
	}
	got, err = renderWebhookURL(
		"https://resultados.tse.jus.br/oficial/{{args.path}}",
		map[string]string{"args.path": "ele2026/a b.json"},
	)
	if err != nil || got != "https://resultados.tse.jus.br/oficial/ele2026/a%20b.json" {
		t.Fatalf("escape space: %s %v", got, err)
	}
	got, err = renderWebhookURL(
		"https://resultados.tse.jus.br/oficial/{{args.path}}",
		map[string]string{"args.path": "x/@evil.com"},
	)
	if err != nil || !strings.Contains(got, "/x/%40evil.com") || strings.Contains(got, "@") {
		t.Fatalf("escape at: %s %v", got, err)
	}
	got, err = renderWebhookURL("https://h/{{args.path}}", map[string]string{"args.path": "foo?x=1"})
	if err != nil || got != "https://h/foo%3Fx%3D1" {
		t.Fatalf("query segment: %s %v", got, err)
	}
	for _, bad := range []string{"../secret", "/etc/passwd", "a//b", "a%2e%2e/b", "ok/../x"} {
		if _, err := renderWebhookURL("https://h/{{args.path}}", map[string]string{"args.path": bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRenderWebhookURLSecretIsRaw(t *testing.T) {
	got, err := renderWebhookURL("https://hooks.example.com/{{secret:slack}}/path", map[string]string{"args.id": "1"})
	if err != nil || got != "https://hooks.example.com/{{secret:slack}}/path" {
		t.Fatalf("secret placeholder preserved: %s %v", got, err)
	}
}

func TestWebhookRedirectBodyAndSizeCap(t *testing.T) {
	var hops int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			hops++
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Set-Cookie", "secret=nope")
			io.WriteString(w, `{"pst":1,"n":9007199254740993}`)
		case "/text":
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, "hello")
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(strings.Repeat("a", 1000)))
		case "/hop":
			http.Redirect(w, r, "/json", http.StatusFound)
		case "/away":
			http.Redirect(w, r, "http://example.com/steal", http.StatusFound)
		case "/meta":
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	patterns := []string{"127.0.0.1"}
	fetch := func(raw string, max int) (int, any, string, error) {
		c := newWebhookHTTPClient(2*time.Second, func(u *url.URL) error {
			if !allowMatch(patterns, u) {
				return errf(403, "webhook host %s is not in the webhook allowlist", u.Hostname())
			}
			return nil
		}, patterns, nil)
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			if e, ok := AsError(err); ok {
				return 0, nil, "", e
			}
			return 0, nil, "", err
		}
		defer resp.Body.Close()
		body, ct, err := readWebhookBody(resp, max)
		return resp.StatusCode, body, ct, err
	}

	status, body, ct, err := fetch(srv.URL+"/hop", 1<<20)
	if err != nil || status != 200 || hops != 1 {
		t.Fatalf("redirect: status %d hops %d err %v", status, hops, err)
	}
	m, ok := body.(map[string]any)
	if !ok || m["pst"] != json.Number("1") || !strings.Contains(ct, "application/json") {
		t.Fatalf("json body %#v ct %s", body, ct)
	}
	if m["n"] != json.Number("9007199254740993") {
		t.Fatalf("number precision %#v", m["n"])
	}
	if strings.Contains(ct, "secret") {
		t.Fatalf("cookie leaked into content type %s", ct)
	}

	_, body, _, err = fetch(srv.URL+"/text", 1<<20)
	if err != nil || body != "hello" {
		t.Fatalf("text %#v %v", body, err)
	}
	if _, _, _, err = fetch(srv.URL+"/big", 100); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("size cap: %v", err)
	}
	if _, _, _, err = fetch(srv.URL+"/away", 1<<20); err == nil || !strings.Contains(err.Error(), "not in the webhook allowlist") {
		t.Fatalf("open redirect: %v", err)
	}
	if _, _, _, err = fetch(srv.URL+"/meta", 1<<20); err == nil || !strings.Contains(err.Error(), "not in the webhook allowlist") {
		t.Fatalf("metadata redirect: %v", err)
	}
}

func TestWebhookDialBlocksLoopbackUnlessListed(t *testing.T) {
	blocked := newWebhookHTTPClient(time.Second, func(*url.URL) error { return nil }, []string{"example.com"}, nil)
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/", nil)
	_, err := blocked.Do(req)
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("loopback: %v", err)
	}
	allowed := newWebhookHTTPClient(time.Second, func(*url.URL) error { return nil }, []string{"127.0.0.1"}, nil)
	req, _ = http.NewRequest(http.MethodGet, "http://127.0.0.1:1/", nil)
	_, err = allowed.Do(req)
	if err == nil || strings.Contains(err.Error(), "blocked") {
		t.Fatalf("explicit loopback should dial: %v", err)
	}
}

func TestCrossHostRedirectDropsManifestHeaders(t *testing.T) {
	manifest := map[string]string{"X-Api-Key": "sekret", "X-Trace": "keep-me"}
	away, _ := http.NewRequest(http.MethodGet, "https://other.example/land", nil)
	away.Header.Set("X-Api-Key", "sekret")
	away.Header.Set("X-Trace", "keep-me")
	away.Header.Set("Flutics-App", "crm")
	away.Header.Set("Flutics-Signature", "t=1,v1=abc")
	away.Header.Set("User-Agent", "Flutics-Webhooks/1")
	stripCrossHostHeaders(away, manifest)
	if away.Header.Get("X-Api-Key") != "" || away.Header.Get("X-Trace") != "" || away.Header.Get("Flutics-App") != "" || away.Header.Get("Flutics-Signature") != "" {
		t.Fatalf("cross-host headers kept: %v", away.Header)
	}
	if away.Header.Get("User-Agent") != "Flutics-Webhooks/1" {
		t.Fatalf("platform header dropped: %v", away.Header)
	}

	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/land" {
			got = r.Header.Clone()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Trailing dot is a different hostname that still dials the same IPv4 listener.
		http.Redirect(w, r, "http://127.0.0.1."+r.Host[strings.Index(r.Host, ":"):]+"/land", http.StatusFound)
	}))
	defer srv.Close()
	c := newWebhookHTTPClient(2*time.Second, func(u *url.URL) error {
		if strings.TrimSuffix(u.Hostname(), ".") == "127.0.0.1" {
			return nil
		}
		return errf(403, "no")
	}, []string{"127.0.0.1"}, manifest)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Api-Key", "sekret")
	req.Header.Set("X-Trace", "keep-me")
	req.Header.Set("Flutics-App", "crm")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("redirect dial: %v", err)
	}
	resp.Body.Close()
	if got.Get("X-Api-Key") != "" || got.Get("X-Trace") != "" || got.Get("Flutics-App") != "" {
		t.Fatalf("followed redirect kept headers: %v", got)
	}
}
