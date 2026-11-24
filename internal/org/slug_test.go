package org

import "testing"

func TestParseSlug(t *testing.T) {
	tests := []struct {
		in    string
		ok    bool
		slug  Slug
		resvd bool
	}{
		{"acme", true, "acme", false},
		{"a1b", true, "a1b", false},
		{"ab", false, "", false},
		{"", false, "", false},
		{"UPPER", true, "upper", false},
		{"www", false, "", true},
		{"api", false, "", true},
		{"not_underscore", false, "", false},
		{"a--b", true, "a--b", false},
	}
	for _, tc := range tests {
		slug, err := ParseSlug(tc.in)
		if tc.ok {
			if err != nil || slug != tc.slug {
				t.Fatalf("%q: got %q, %v; want %q", tc.in, slug, err, tc.slug)
			}
		} else if err == nil {
			t.Fatalf("%q: expected error", tc.in)
		} else if tc.resvd && err != ErrReservedSlug {
			t.Fatalf("%q: want ErrReservedSlug, got %v", tc.in, err)
		}
	}
}
