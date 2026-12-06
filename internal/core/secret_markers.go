package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
)

const secretMarkerPrefix = "_fltS_"

const (
	secretSlotURL    = "url"
	secretSlotJSON   = "json"
	secretSlotHeader = "header"
)

func newSecretMarker(secretName string, slots map[string]string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	marker := secretMarkerPrefix + hex.EncodeToString(b) + "_"
	slots[marker] = secretName
	return marker
}

// reserveManifestSecretPlaceholders replaces manifest {{secret:name}} with unforgeable markers before user args are rendered.
func reserveManifestSecretPlaceholders(s string, slots map[string]string, slotCtx map[string]string, kind string) string {
	return tmplRe.ReplaceAllStringFunc(s, func(m string) string {
		k := tmplRe.FindStringSubmatch(m)[1]
		if name, ok := strings.CutPrefix(k, "secret:"); ok {
			marker := newSecretMarker(name, slots)
			if slotCtx != nil && kind != "" {
				slotCtx[marker] = kind
			}
			return marker
		}
		return m
	})
}

// escapeSecretForSlot escapes a substituted value (a secret, or a template
// value in a JSON body) for the position it lands in.
func escapeSecretForSlot(secret, kind string) string {
	switch kind {
	case secretSlotJSON:
		b, err := json.Marshal(secret)
		if err != nil {
			return secret
		}
		s := string(b)
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			return s[1 : len(s)-1]
		}
		return s
	case secretSlotURL:
		// Default when position unknown; applySecretMarkers uses replaceMarkerWithSecret for URLs.
		return url.PathEscape(secret)
	case secretSlotHeader:
		return strings.NewReplacer("\r", "", "\n", "").Replace(secret)
	default:
		return secret
	}
}

func (s *Service) applySecretMarkers(ctx context.Context, rt *appRuntime, in string, slots, slotCtx map[string]string, consumer string) (string, error) {
	if in == "" || len(slots) == 0 {
		return in, nil
	}
	var rerr error
	out := in
	for marker, name := range slots {
		if !strings.Contains(out, marker) {
			continue
		}
		v, err := s.resolveAppSecret(ctx, rt, name, consumer)
		if err != nil {
			rerr = err
			break
		}
		kind := secretSlotHeader
		if slotCtx != nil {
			if k, ok := slotCtx[marker]; ok && k != "" {
				kind = k
			}
		}
		out = replaceMarkerWithSecret(out, marker, v, kind)
	}
	return out, rerr
}

func replaceMarkerWithSecret(in, marker, secret, kind string) string {
	if kind == secretSlotURL {
		pos := strings.Index(in, marker)
		if pos < 0 {
			return in
		}
		escaped := url.PathEscape(secret)
		if q := strings.Index(in, "?"); q >= 0 && pos > q {
			escaped = url.QueryEscape(secret)
		}
		return strings.ReplaceAll(in, marker, escaped)
	}
	return strings.ReplaceAll(in, marker, escapeSecretForSlot(secret, kind))
}
