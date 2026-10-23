package core

import (
	"encoding/json"
	"strings"
	"unicode"
)

// SSOEmailDomainList is the API JSON form of configured SSO email domains.
type SSOEmailDomainList []string

// UnmarshalJSON accepts a JSON array of domains or one string containing several domains.
func (l *SSOEmailDomainList) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] == 'n' { // null
		*l = nil
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		parsed, err := ParseSSOEmailDomains([]string{s})
		if err != nil {
			return err
		}
		*l = SSOEmailDomainList(parsed)
		return nil
	}
	var raw []string
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	parsed, err := ParseSSOEmailDomains(raw)
	if err != nil {
		return err
	}
	*l = SSOEmailDomainList(parsed)
	return nil
}

// ParseSSOEmailDomains splits, normalizes, dedupes, and validates SSO email domains.
func ParseSSOEmailDomains(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, chunk := range in {
		for _, raw := range splitSSOEmailDomainTokens(chunk) {
			d, err := normalizeOneSSOEmailDomain(raw)
			if err != nil {
				return nil, err
			}
			if d == "" {
				continue
			}
			if seen[d] {
				continue
			}
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

func splitSSOEmailDomainTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || unicode.IsSpace(r)
	})
}

func normalizeOneSSOEmailDomain(raw string) (string, error) {
	d := strings.TrimSpace(strings.ToLower(raw))
	d = strings.TrimPrefix(d, "@")
	d = strings.TrimSpace(d)
	if d == "" {
		return "", nil
	}
	if err := validateSSOEmailDomain(d); err != nil {
		return "", err
	}
	return d, nil
}

func validateSSOEmailDomain(d string) error {
	if len(d) > 253 {
		return errf(400, "invalid SSO email domain %q: too long", d)
	}
	if strings.Contains(d, "@") || strings.ContainsAny(d, "/\\") {
		return errf(400, "invalid SSO email domain %q", d)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return errf(400, "invalid SSO email domain %q", d)
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return errf(400, "invalid SSO email domain %q", d)
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return errf(400, "invalid SSO email domain %q", d)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return errf(400, "invalid SSO email domain %q", d)
			}
		}
	}
	return nil
}
