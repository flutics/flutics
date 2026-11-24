package manifest

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	FileFlutics = "flutics.yaml"
	FileMeadow  = "meadow.yaml"
)

// DiscoverPath returns the manifest file path under dir (flutics.yaml before meadow.yaml).
func DiscoverPath(dir string) (string, error) {
	flutics := filepath.Join(dir, FileFlutics)
	meadow := filepath.Join(dir, FileMeadow)
	fOk := fileExists(flutics)
	mOk := fileExists(meadow)
	switch {
	case fOk && mOk:
		return "", fmt.Errorf("both %s and %s exist in %s; keep only one manifest file", FileFlutics, FileMeadow, dir)
	case fOk:
		return flutics, nil
	case mOk:
		return meadow, nil
	default:
		return "", fmt.Errorf("no %s or %s in %s", FileFlutics, FileMeadow, dir)
	}
}

// ReadDir loads the manifest bytes from dir.
func ReadDir(dir string) ([]byte, string, error) {
	p, err := DiscoverPath(dir)
	if err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(p)
	return b, filepath.Base(p), err
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}