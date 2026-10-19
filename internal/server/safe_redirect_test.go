package server

import "testing"

func TestSafeRedirectPath(t *testing.T) {
	ok := map[string]string{
		"/w/acme/home":          "/w/acme/home",
		"/w/x/apps/sales?tab=1": "/w/x/apps/sales?tab=1",
		"/w/x/apps/sales/focus": "/w/x/apps/sales/focus",
	}
	for in, want := range ok {
		if got := SafeRedirectPath(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
	for _, bad := range []string{
		"", "w/acme", "//evil.com", "/\\evil", "https://x", "/login", "/login?x=1",
		"javascript:alert(1)", "/w/acme\n/home",
	} {
		if got := SafeRedirectPath(bad); got != "" {
			t.Fatalf("%q: got %q", bad, got)
		}
	}
}

func TestSSOStateCarriesNext(t *testing.T) {
	st := ssoState{WS: "acme", State: "s", Nonce: "n", Verifier: "v", Exp: 1, Next: "/w/acme/apps/crm"}
	b, err := marshalSSOState(st)
	if err != nil {
		t.Fatal(err)
	}
	var out ssoState
	if err := unmarshalSSOState(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Next != st.Next {
		t.Fatalf("next: got %q", out.Next)
	}
}
