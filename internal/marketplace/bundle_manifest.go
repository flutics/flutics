package marketplace

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/flutics/flutics/internal/manifest"
	"gopkg.in/yaml.v3"
)

const (
	minBundleApps = 1
	maxBundleApps = 20
)

var appRefRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._+-]*)/([A-Za-z0-9][A-Za-z0-9._+-]*)@([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?)$`)

// AppRef is publisher/slug@version from a bundle manifest.
type AppRef struct {
	Publisher string
	Slug      string
	Version   string
}

func (r AppRef) Key() string { return r.Publisher + "/" + r.Slug + "@" + r.Version }

// BundleManifest is the signed bundle listing manifest (kind: bundle).
type BundleManifest struct {
	Kind    string
	Name    string
	Slug    string
	Version string
	Apps    []AppRef
	Groups  []manifest.GroupDecl
}

// ManifestKind reads the top-level kind from manifest YAML without full validation.
func ManifestKind(manifest []byte) string {
	var head struct {
		Kind string `yaml:"kind"`
	}
	_ = yaml.Unmarshal(manifest, &head)
	return strings.TrimSpace(head.Kind)
}

// ParseAppRef parses publisher/slug@version.
func ParseAppRef(s string) (AppRef, error) {
	s = strings.TrimSpace(s)
	m := appRefRe.FindStringSubmatch(s)
	if m == nil {
		return AppRef{}, errors.New("invalid app reference")
	}
	return AppRef{Publisher: m[1], Slug: m[2], Version: m[3]}, nil
}

// ParseBundleManifest validates a signed bundle manifest body.
func ParseBundleManifest(body []byte) (*BundleManifest, error) {
	var raw struct {
		Manifest int                  `yaml:"manifest"`
		Kind     string               `yaml:"kind"`
		Name     string               `yaml:"name"`
		Slug     string               `yaml:"slug"`
		Version  string               `yaml:"version"`
		Apps     []string             `yaml:"apps"`
		Groups   []manifest.GroupDecl `yaml:"groups"`
	}
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("invalid bundle manifest")
	}
	if raw.Manifest != 1 {
		return nil, errors.New("bundle manifest version must be 1")
	}
	if strings.TrimSpace(raw.Kind) != "bundle" {
		return nil, errors.New("kind must be bundle")
	}
	if strings.TrimSpace(raw.Slug) == "" || strings.TrimSpace(raw.Version) == "" {
		return nil, errors.New("bundle slug and version are required")
	}
	n := len(raw.Apps)
	if n < minBundleApps || n > maxBundleApps {
		return nil, fmt.Errorf("bundle must list %d–%d apps", minBundleApps, maxBundleApps)
	}
	seen := map[string]bool{}
	out := make([]AppRef, 0, n)
	for _, line := range raw.Apps {
		ref, err := ParseAppRef(line)
		if err != nil {
			return nil, err
		}
		if err := checkSegments(ref.Publisher, ref.Slug, ref.Version); err != nil {
			return nil, err
		}
		if seen[ref.Slug] { // cells install by slug, whoever the publisher is
			return nil, errors.New("duplicate app in bundle")
		}
		seen[ref.Slug] = true
		out = append(out, ref)
	}
	if err := manifest.DeclaredGroupsError(manifest.ValidateDeclaredGroups("groups", raw.Groups)); err != nil {
		return nil, err
	}
	return &BundleManifest{
		Kind: "bundle", Name: raw.Name, Slug: raw.Slug, Version: raw.Version, Apps: out, Groups: raw.Groups,
	}, nil
}
