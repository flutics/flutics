package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Manifest is written by web/scripts/build-toolchain.mjs into each toolchain version dir.
type Manifest struct {
	BuildID string `json:"build_id"`
}

var manifestCache sync.Map // version -> Manifest

// LoadManifest reads dist-toolchain/{ver}/manifest.json (cached).
func LoadManifest(toolchainDir, ver string) (Manifest, bool) {
	if v, ok := manifestCache.Load(ver); ok {
		return v.(Manifest), true
	}
	p := filepath.Join(toolchainDir, ver, "manifest.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return Manifest{}, false
	}
	var m Manifest
	if json.Unmarshal(b, &m) != nil || m.BuildID == "" {
		return Manifest{}, false
	}
	manifestCache.Store(ver, m)
	return m, true
}

// CacheControl returns Cache-Control for GET /tc/{ver}/{file}.
func CacheControl(file, queryV, buildID string) string {
	if buildID != "" && queryV == buildID {
		return "public, max-age=31536000, immutable"
	}
	// esbuild code-split chunks are content-hashed in the filename.
	if strings.HasPrefix(file, "c-") && strings.HasSuffix(file, ".js") {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

// ItemURL is /tc/{ver}/{file} with optional ?v=buildID.
func ItemURL(ver, file, buildID string) string {
	u := "/tc/" + ver + "/" + file
	if buildID != "" {
		u += "?v=" + buildID
	}
	return u
}
