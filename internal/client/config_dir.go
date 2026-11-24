package client

import (
	"os"
	"path/filepath"

	"github.com/meadow-platform/meadow/internal/config"
)

func configBases() []string {
	var bases []string
	if h := os.Getenv("XDG_CONFIG_HOME"); h != "" {
		bases = append(bases, h)
	}
	if h, err := os.UserConfigDir(); err == nil {
		bases = append(bases, h)
	}
	return bases
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ConfigPath finds config.json using FLUTICS/MEADOW config dir, then XDG flutics/meadow paths.
func configReadPath() string {
	if v, ok := config.LookupEnv("CONFIG_DIR"); ok {
		p := filepath.Join(v, "config.json")
		if fileExists(p) {
			return p
		}
	}
	for _, base := range configBases() {
		p := filepath.Join(base, "flutics", "config.json")
		if fileExists(p) {
			return p
		}
	}
	for _, base := range configBases() {
		p := filepath.Join(base, "meadow", "config.json")
		if fileExists(p) {
			return p
		}
	}
	return configWritePath()
}

func configWritePath() string {
	if v, ok := config.LookupEnv("CONFIG_DIR"); ok {
		return filepath.Join(v, "config.json")
	}
	for _, base := range configBases() {
		return filepath.Join(base, "flutics", "config.json")
	}
	return filepath.Join(".", "flutics", "config.json")
}