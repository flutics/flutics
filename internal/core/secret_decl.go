package core

import "github.com/meadow-platform/meadow/internal/manifest"

// declaredSecret reports whether the manifest lists name under secrets:.
func declaredSecret(m *manifest.Manifest, name string) bool {
	for _, sr := range m.Secrets {
		if sr != nil && sr.Name == name {
			return true
		}
	}
	return false
}
