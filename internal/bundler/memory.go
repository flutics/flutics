package bundler

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// Limits for in-memory builds (remote MCP publish).
const (
	MaxFiles     = 200
	MaxFileBytes = 1 << 20
	MaxTotal     = 4 << 20
)

var loaders = map[string]api.Loader{".tsx": api.LoaderTSX, ".ts": api.LoaderTS, ".jsx": api.LoaderJSX, ".js": api.LoaderJS,
	".json": api.LoaderJSON, ".css": api.LoaderText, ".svg": api.LoaderDataURL, ".png": api.LoaderDataURL}

// BuildFiles compiles an app from in-memory sources (path → contents, e.g.
// "src/main.tsx"). It never reads the filesystem: imports resolve only to the
// given files (relative paths) or to toolchain externals; anything else fails.
func BuildFiles(files map[string]string, minify bool) ([]byte, error) {
	if len(files) > MaxFiles {
		return nil, fmt.Errorf("too many files (max %d)", MaxFiles)
	}
	clean := map[string]string{}
	total := 0
	for p, c := range files {
		cp := path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
		if strings.Contains(p, "..") || cp == "/" {
			return nil, fmt.Errorf("invalid file path %q", p)
		}
		if len(c) > MaxFileBytes {
			return nil, fmt.Errorf("%s is larger than 1 MB", p)
		}
		total += len(c)
		clean[cp] = c
	}
	if total > MaxTotal {
		return nil, errors.New("sources larger than 4 MB")
	}
	entry := ""
	for _, n := range []string{"/src/main.tsx", "/src/main.jsx", "/src/main.ts", "/src/main.js"} {
		if _, ok := clean[n]; ok {
			entry = n
			break
		}
	}
	if entry == "" {
		return nil, errors.New("no entry found (expected src/main.tsx)")
	}
	external := map[string]bool{}
	for _, e := range Externals {
		external[e] = true
	}
	mem := api.Plugin{Name: "flutics-memory", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: ".*"}, func(a api.OnResolveArgs) (api.OnResolveResult, error) {
			if a.Kind == api.ResolveEntryPoint {
				return api.OnResolveResult{Path: entry, Namespace: "mem"}, nil
			}
			if external[a.Path] {
				return api.OnResolveResult{Path: a.Path, External: true}, nil
			}
			if !strings.HasPrefix(a.Path, "./") && !strings.HasPrefix(a.Path, "../") {
				return api.OnResolveResult{}, fmt.Errorf("cannot import %q: only relative files and %s are available", a.Path, strings.Join(Externals, ", "))
			}
			base := path.Join(path.Dir(a.Importer), a.Path)
			for _, cand := range []string{base, base + ".tsx", base + ".ts", base + ".jsx", base + ".js", base + "/index.tsx", base + "/index.ts", base + "/index.js"} {
				if _, ok := clean[cand]; ok {
					return api.OnResolveResult{Path: cand, Namespace: "mem"}, nil
				}
			}
			return api.OnResolveResult{}, fmt.Errorf("cannot resolve %q", a.Path)
		})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "mem"}, func(a api.OnLoadArgs) (api.OnLoadResult, error) {
			c, ok := clean[a.Path]
			if !ok {
				return api.OnLoadResult{}, fmt.Errorf("missing %s", a.Path)
			}
			l, ok := loaders[path.Ext(a.Path)]
			if !ok {
				return api.OnLoadResult{}, fmt.Errorf("unsupported file type %s", a.Path)
			}
			return api.OnLoadResult{Contents: &c, Loader: l}, nil
		})
	}}
	res := api.Build(api.BuildOptions{
		EntryPoints: []string{entry}, Bundle: true, Write: false, Format: api.FormatESModule, Platform: api.PlatformBrowser,
		Target: api.ES2020, JSX: api.JSXAutomatic, MinifyWhitespace: minify, MinifySyntax: minify, MinifyIdentifiers: minify,
		Outfile: "app.js", LogLevel: api.LogLevelSilent, Plugins: []api.Plugin{mem},
		Banner: map[string]string{"js": "/* flutics app bundle */"},
	})
	return output(res)
}

func output(res api.BuildResult) ([]byte, error) {
	if len(res.Errors) > 0 {
		msgs := []string{}
		for _, m := range res.Errors {
			loc := ""
			if m.Location != nil {
				loc = fmt.Sprintf("%s:%d:%d: ", strings.TrimPrefix(m.Location.File, "mem:/"), m.Location.Line, m.Location.Column)
			}
			msgs = append(msgs, loc+m.Text)
		}
		return nil, errors.New("build failed:\n  " + strings.Join(msgs, "\n  "))
	}
	for _, f := range res.OutputFiles {
		if strings.HasSuffix(f.Path, ".js") {
			return f.Contents, nil
		}
	}
	return nil, errors.New("build produced no output")
}
