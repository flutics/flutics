package config

import (
	"log/slog"
	"os"
	"strings"
	"sync"
)

var (
	envConflictOnce   sync.Map // name -> struct{}
	deprecationOnce   sync.Once
	meadowFallback    bool
	silenceRenameWarn bool
)

func init() {
	silenceRenameWarn = isTruthy(os.Getenv("FLUTICS_SILENCE_RENAME_WARNING")) ||
		isTruthy(os.Getenv("MEADOW_SILENCE_RENAME_WARNING"))
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// LookupEnv reads FLUTICS_<name> first, then MEADOW_<name>. Name has no FLUTICS_/MEADOW_ prefix.
// Empty values are treated as unset (matching legacy env() behaviour).
func LookupEnv(name string) (string, bool) {
	fluticsKey := "FLUTICS_" + name
	meadowKey := "MEADOW_" + name
	fv := strings.TrimSpace(os.Getenv(fluticsKey))
	mv := strings.TrimSpace(os.Getenv(meadowKey))
	if fv != "" {
		if mv != "" && mv != fv {
			if _, loaded := envConflictOnce.LoadOrStore(name, struct{}{}); !loaded {
				slog.Warn("FLUTICS and MEADOW environment values differ; using FLUTICS", "variable", name)
			}
		}
		return fv, true
	}
	if mv != "" {
		meadowFallback = true
		return mv, true
	}
	return "", false
}

// LookupSecretEnv reads FLUTICS_SECRET_<name> then MEADOW_SECRET_<name>.
func LookupSecretEnv(name string) (string, bool) {
	return LookupEnv("SECRET_" + strings.ToUpper(name))
}

// Env returns the configured value or def when unset or empty.
func Env(name, def string) string {
	if v, ok := LookupEnv(name); ok {
		return v
	}
	return def
}

// EnvPlain returns an unprefixed environment variable (e.g. DATABASE_URL).
func EnvPlain(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func anyFluticsEnvSet() bool {
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "FLUTICS_") {
			return true
		}
	}
	return false
}

// LogRenameDeprecation logs once per process when only legacy MEADOW_* names are in use.
func LogRenameDeprecation() {
	if silenceRenameWarn || !meadowFallback || anyFluticsEnvSet() {
		return
	}
	deprecationOnce.Do(func() {
		slog.Warn("Old configuration names are in use; FLUTICS_* names are preferred. See the 1.9 upgrade notes.")
	})
}

func getenv(name string) string {
	if v, ok := LookupEnv(name); ok {
		return v
	}
	return ""
}