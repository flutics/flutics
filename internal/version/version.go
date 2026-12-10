// Package version holds the build version (set with -ldflags "-X github.com/flutics/flutics/internal/version.Version=v1.2.3").
package version

import (
	"runtime/debug"
	"strings"
)

// DevVersion is reported when neither ldflags nor the Go build info carry a
// version.
const DevVersion = "0.0.0-dev"

// Version is the Flutics release. The release and container builds set it with
// -ldflags; a plain `go build` falls back to the module or VCS stamp that Go
// embeds (see resolve) instead of reporting 0.0.0-dev.
var Version = DevVersion

func init() {
	Version = resolve(Version, buildInfo())
}

// buildInfo is a variable so tests can supply nil without a real build.
var buildInfo = func() *debug.BuildInfo {
	info, _ := debug.ReadBuildInfo()
	return info
}

// resolve keeps ldflags precedence and otherwise reports the module version,
// then the VCS revision (short, with -dirty for uncommitted changes).
func resolve(ldflags string, info *debug.BuildInfo) string {
	if v := strings.TrimSpace(ldflags); v != "" && v != DevVersion {
		return v
	}
	return buildInfoVersion(info)
}

func buildInfoVersion(info *debug.BuildInfo) string {
	if info == nil {
		return DevVersion
	}
	if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
		return v
	}
	var revision string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = strings.TrimSpace(s.Value)
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if revision == "" {
		return DevVersion
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if dirty {
		revision += "-dirty"
	}
	return revision
}
