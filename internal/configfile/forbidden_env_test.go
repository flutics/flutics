package configfile

import "testing"

func TestForbiddenEnvVar(t *testing.T) {
	for _, name := range ForbiddenEnvVars {
		if !ForbiddenEnvVar(name) {
			t.Fatalf("%q should be forbidden", name)
		}
	}
	if ForbiddenEnvVar("FLUTICS_OIDC_CLIENT_SECRET") {
		t.Fatal("FLUTICS_OIDC_CLIENT_SECRET is a legitimate identity.from_env name")
	}
	if !ForbiddenEnvVar("FLUTICS_SECRET_MYHOOK") {
		t.Fatal("per-action webhook signing env names must be forbidden")
	}
	if ForbiddenEnvVar("SNOWFLAKE_PASSWORD") {
		t.Fatal("workspace secrets use operator-chosen names")
	}
}
