package version

import (
	"runtime/debug"
	"testing"
)

func info(version string, settings ...debug.BuildSetting) *debug.BuildInfo {
	return &debug.BuildInfo{Main: debug.Module{Version: version}, Settings: settings}
}

func TestResolve(t *testing.T) {
	const rev = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name    string
		ldflags string
		info    *debug.BuildInfo
		want    string
	}{
		{
			name:    "ldflags win over build info",
			ldflags: "v1.9.0",
			info:    info("v1.8.0"),
			want:    "v1.9.0",
		},
		{
			name:    "default ldflags fall through to module version",
			ldflags: DevVersion,
			info:    info("v1.9.0"),
			want:    "v1.9.0",
		},
		{
			name:    "empty ldflags fall through to module version",
			ldflags: "",
			info:    info("v1.9.0"),
			want:    "v1.9.0",
		},
		{
			name: "(devel) reports the short revision",
			info: info("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: rev}),
			want: "0123456",
		},
		{
			name: "dirty tree is marked",
			info: info("(devel)",
				debug.BuildSetting{Key: "vcs.revision", Value: rev},
				debug.BuildSetting{Key: "vcs.modified", Value: "true"},
			),
			want: "0123456-dirty",
		},
		{
			name: "clean tree is not marked",
			info: info("(devel)",
				debug.BuildSetting{Key: "vcs.revision", Value: rev},
				debug.BuildSetting{Key: "vcs.modified", Value: "false"},
			),
			want: "0123456",
		},
		{
			name: "short revision is kept as is",
			info: info("(devel)", debug.BuildSetting{Key: "vcs.revision", Value: "abc1234"}),
			want: "abc1234",
		},
		{
			name: "no build info",
			info: nil,
			want: DevVersion,
		},
		{
			name: "no module version and no VCS stamp",
			info: info("(devel)"),
			want: DevVersion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolve(tt.ldflags, tt.info); got != tt.want {
				t.Fatalf("resolve(%q) = %q, want %q", tt.ldflags, got, tt.want)
			}
		})
	}
}

func TestVersionIsResolved(t *testing.T) {
	if Version == "" {
		t.Fatal("Version must not be empty after init")
	}
}
