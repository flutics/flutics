package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
)

const secretMarkerPrefix = "_mdwS_"

func newSecretMarker(secretName string, slots map[string]string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	marker := secretMarkerPrefix + hex.EncodeToString(b) + "_"
	slots[marker] = secretName
	return marker
}

// reserveManifestSecretPlaceholders replaces manifest {{secret:name}} with unforgeable markers before user args are rendered.
func reserveManifestSecretPlaceholders(s string, slots map[string]string) string {
	return tmplRe.ReplaceAllStringFunc(s, func(m string) string {
		k := tmplRe.FindStringSubmatch(m)[1]
		if name, ok := strings.CutPrefix(k, "secret:"); ok {
			return newSecretMarker(name, slots)
		}
		return m
	})
}

func (s *Service) applySecretMarkers(ctx context.Context, rt *appRuntime, in string, slots map[string]string, consumer string) (string, error) {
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
		out = strings.ReplaceAll(out, marker, v)
	}
	return out, rerr
}
