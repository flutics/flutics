// Package bundler compiles an app's src/ into a single ESM bundle (dist/app.js)
// with esbuild. Toolchain packages are externals resolved by the import map on
// the content origin, so apps ship only their own code.
package bundler

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/evanw/esbuild/pkg/api"
)

// Externals provided by the toolchain import map.
var Externals = []string{"react", "react/jsx-runtime", "react-dom", "react-dom/client", "antd", "@ant-design/icons", "dayjs", "i18next", "react-i18next", "@flutics/sdk"}

// Entry finds the app entry file in dir.
func Entry(dir string) (string, error) {
	for _, n := range []string{"src/main.tsx", "src/main.jsx", "src/main.ts", "src/main.js"} {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no entry found (expected src/main.tsx)")
}

// Build compiles the app in dir and returns the bundle bytes.
func Build(dir string, minify bool) ([]byte, error) {
	entry, err := Entry(dir)
	if err != nil {
		return nil, err
	}
	res := api.Build(api.BuildOptions{
		EntryPoints:       []string{entry},
		Bundle:            true,
		Write:             false,
		Format:            api.FormatESModule,
		Platform:          api.PlatformBrowser,
		Target:            api.ES2020,
		JSX:               api.JSXAutomatic,
		External:          Externals,
		MinifyWhitespace:  minify,
		MinifySyntax:      minify,
		MinifyIdentifiers: minify,
		Outfile:           "app.js",
		LogLevel:          api.LogLevelSilent,
		Loader:            map[string]api.Loader{".svg": api.LoaderDataURL, ".png": api.LoaderDataURL, ".css": api.LoaderText},
		Banner:            map[string]string{"js": "/* flutics app bundle */"},
	})
	return output(res)
}
