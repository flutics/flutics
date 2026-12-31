package config

import (
	"reflect"
	"testing"
)

// The default must be the public collector. An internal compose host (for
// example telemetry:18091) is only reachable from the receiver's own stack, so
// installs that inherit it can never deliver a report.
func TestDefaultTelemetryURL(t *testing.T) {
	const want = "https://telemetry.flutics.com/v1/ping"
	if DefaultTelemetryURL != want {
		t.Fatalf("DefaultTelemetryURL = %q, want %q", DefaultTelemetryURL, want)
	}

	t.Setenv("FLUTICS_TELEMETRY_URL", "")
	if got := Load().TelemetryURL; got != want {
		t.Fatalf("TelemetryURL without override = %q, want %q", got, want)
	}

	t.Setenv("FLUTICS_TELEMETRY_URL", "https://collector.example.com/v1/ping")
	if got := Load().TelemetryURL; got != "https://collector.example.com/v1/ping" {
		t.Fatalf("TelemetryURL override = %q", got)
	}
}

func TestConfigEnvAllowlistFromEnv(t *testing.T) {
	t.Setenv("FLUTICS_CONFIG_ENV_ALLOWLIST", " A, B ")
	want := []string{"A", "B"}
	if got := Load().ConfigEnvAllowlist; !reflect.DeepEqual(got, want) {
		t.Fatalf("ConfigEnvAllowlist = %v, want %v", got, want)
	}
	t.Setenv("FLUTICS_CONFIG_ENV_ALLOWLIST", "")
	if got := Load().ConfigEnvAllowlist; len(got) != 0 {
		t.Fatalf("empty allowlist = %v", got)
	}
}
