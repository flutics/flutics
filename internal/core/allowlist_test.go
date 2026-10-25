package core

import (
	"net"
	"net/url"
	"testing"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAllowlistMatch(t *testing.T) {
	cases := []struct {
		pattern, raw string
		ok           bool
	}{
		{"resultados.tse.jus.br", "https://resultados.tse.jus.br/oficial/ele2026/x.json", true},
		{"resultados.tse.jus.br", "https://evil.tse.jus.br/oficial", false},
		{"*.example.com", "https://a.example.com/x", true},
		{"*.example.com", "https://a.b.example.com/x", true},
		{"*.example.com", "https://example.com/x", false},
		{"*.example.com", "https://notexample.com/x", false},
		{"*.example.co.uk", "https://a.example.co.uk/x", true},
		{"*.example.co.uk", "https://example.co.uk/x", false},
		{"https://example.com/oficial", "https://example.com/oficial/ele2026", true},
		{"https://example.com/oficial", "https://example.com/oficial", true},
		{"https://example.com/oficial", "https://example.com/oficial-evil", false},
		{"https://example.com/oficial", "http://example.com/oficial", false},
		{"example.com", "https://example.com:8443/a", true},
		{"example.com:8443", "https://example.com/a", false},
		{"example.com:443", "https://example.com/a", true},
		{"127.0.0.1", "http://127.0.0.1:12345/in", true},
	}
	for _, tc := range cases {
		e, err := ParseAllowPattern(tc.pattern)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.pattern, err)
		}
		if got := e.Match(mustURL(t, tc.raw)); got != tc.ok {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.raw, got, tc.ok)
		}
	}
}

func TestAllowlistRejectsBadPatterns(t *testing.T) {
	for _, raw := range []string{
		"",
		"*",
		"*.com",
		"*.co.uk",
		"*.com.au",
		"http://user:pass@example.com",
		"https://",
		"example.com/../secret",
		"example.com/a//b",
		"not a host",
		"http://example.com?x=1",
	} {
		if _, err := ParseAllowPattern(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestAllowlistCanonicalRoundTrip(t *testing.T) {
	e, err := ParseAllowPattern("HTTPS://Example.COM/Oficial")
	if err != nil {
		t.Fatal(err)
	}
	if e.String() != "https://example.com/Oficial" {
		t.Fatalf("canonical %q", e.String())
	}
	again, err := ParseAllowPattern(e.String())
	if err != nil || again.String() != e.String() {
		t.Fatalf("round trip %v %v", again, err)
	}
}

func TestChooseDialIPBlocksPrivateUnlessExplicit(t *testing.T) {
	pub := net.ParseIP("8.8.8.8")
	priv := net.ParseIP("10.1.2.3")
	link := net.ParseIP("169.254.169.254")
	loop := net.ParseIP("127.0.0.1")
	mapped := net.ParseIP("::ffff:10.1.2.3")
	cgnat := net.ParseIP("100.64.0.1")
	v6 := net.ParseIP("::1")

	if ip, err := chooseDialIP([]net.IP{priv, pub}, []string{"example.com"}); err != nil || !ip.Equal(pub) {
		t.Fatalf("public pin: %v %v", ip, err)
	}
	if _, err := chooseDialIP([]net.IP{priv}, []string{"example.com"}); err == nil {
		t.Fatal("private hostname should be blocked")
	}
	if _, err := chooseDialIP([]net.IP{link}, []string{"*.example.com"}); err == nil {
		t.Fatal("link-local should be blocked")
	}
	if _, err := chooseDialIP([]net.IP{mapped}, []string{"example.com"}); err == nil {
		t.Fatal("v4-mapped private should be blocked")
	}
	if _, err := chooseDialIP([]net.IP{cgnat}, []string{"example.com"}); err == nil {
		t.Fatal("cgnat should be blocked")
	}
	if _, err := chooseDialIP([]net.IP{v6}, []string{"example.com"}); err == nil {
		t.Fatal("::1 should be blocked")
	}
	for _, raw := range []string{"0.1.2.3", "192.0.0.8", "198.18.0.1", "198.19.255.1"} {
		if _, err := chooseDialIP([]net.IP{net.ParseIP(raw)}, []string{"example.com"}); err == nil {
			t.Fatalf("%s should be blocked", raw)
		}
	}
	if ip, err := chooseDialIP([]net.IP{net.ParseIP("192.0.2.1")}, []string{"example.com"}); err != nil || !ip.Equal(net.ParseIP("192.0.2.1").To4()) {
		t.Fatalf("documentation range: %v %v", ip, err)
	}
	if ip, err := chooseDialIP([]net.IP{loop}, []string{"127.0.0.1"}); err != nil || !ip.Equal(loop.To4()) {
		t.Fatalf("explicit loopback: %v %v", ip, err)
	}
	if ip, err := chooseDialIP([]net.IP{priv}, []string{"http://10.1.2.3/internal"}); err != nil || !ip.Equal(priv.To4()) {
		t.Fatalf("explicit private: %v %v", ip, err)
	}
	if _, err := chooseDialIP([]net.IP{loop}, []string{"localhost"}); err != nil {
		t.Fatalf("localhost allows loopback: %v", err)
	}
}
