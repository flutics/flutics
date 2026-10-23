package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseSSOEmailDomains_multiSeparator(t *testing.T) {
	got, err := ParseSSOEmailDomains([]string{"example.com\nexample.org", " third.test "})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"example.com", "example.org", "third.test"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestParseSSOEmailDomains_dedupeAndAt(t *testing.T) {
	got, err := ParseSSOEmailDomains([]string{"@Example.COM", "example.com", "other.org"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"example.com", "other.org"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestParseSSOEmailDomains_invalidPerDomain(t *testing.T) {
	_, err := ParseSSOEmailDomains([]string{"not-a-domain"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "invalid SSO email domain") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestSSOEmailDomainList_unmarshalString(t *testing.T) {
	var list SSOEmailDomainList
	if err := json.Unmarshal([]byte(`"example.com, example.org"`), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0] != "example.com" || list[1] != "example.org" {
		t.Fatalf("got %v", list)
	}
}

func TestSSOEmailDomainList_unmarshalArray(t *testing.T) {
	var list SSOEmailDomainList
	if err := json.Unmarshal([]byte(`["a.test\nb.test"]`), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0] != "a.test" || list[1] != "b.test" {
		t.Fatalf("got %v", list)
	}
}
