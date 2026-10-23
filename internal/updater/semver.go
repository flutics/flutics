package updater

import (
	"strconv"
	"strings"
)

// parseSemver returns major, minor, patch for a strict X.Y.Z release tag.
func parseSemver(tag string) (major, minor, patch int, ok bool) {
	tag = strings.TrimPrefix(strings.TrimSpace(tag), "v")
	parts := strings.Split(tag, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return 0, 0, 0, false
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return 0, 0, 0, false
	}
	patch, err = strconv.Atoi(parts[2])
	if err != nil || patch < 0 {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}

// compareSemver compares two X.Y.Z tags. Returns -1 if a<b, 0 if equal, 1 if a>b.
func compareSemver(a, b string) int {
	am, an, ap, okA := parseSemver(a)
	bm, bn, bp, okB := parseSemver(b)
	if !okA || !okB {
		return 0
	}
	if am != bm {
		if am < bm {
			return -1
		}
		return 1
	}
	if an != bn {
		if an < bn {
			return -1
		}
		return 1
	}
	if ap != bp {
		if ap < bp {
			return -1
		}
		return 1
	}
	return 0
}

// newestInMajor picks the greatest X.Y.Z tag with the same major as current.
func newestInMajor(tags []string, current string) string {
	cm, _, _, ok := parseSemver(current)
	if !ok {
		return ""
	}
	best := ""
	for _, t := range tags {
		m, _, _, ok := parseSemver(t)
		if !ok || m != cm {
			continue
		}
		if best == "" || compareSemver(t, best) > 0 {
			best = t
		}
	}
	return best
}
