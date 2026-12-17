// Package approute builds Flutics shell URLs for embedded apps.
package approute

import (
	"strings"
)

// Build returns a shell pathname (no origin, no query) for an app sub-path.
func Build(wsSlug, appSlug, appPath string, focus bool) string {
	if appPath == "" {
		appPath = "/"
	}
	if !strings.HasPrefix(appPath, "/") {
		appPath = "/" + appPath
	}
	base := "/w/" + wsSlug + "/apps/" + appSlug
	if focus {
		base += "/focus"
	}
	if appPath == "/" {
		return base
	}
	return base + appPath
}

// ShellURL is the signed-in shell link for an app (FLUTICS_PUBLIC_URL + /w/{ws}/apps/{slug}).
func ShellURL(publicOrigin, wsSlug, appSlug string) string {
	return strings.TrimRight(publicOrigin, "/") + Build(wsSlug, appSlug, "/", false)
}

// PublicShellURL is the anonymous public shell link (/p/{ws}/{slug} on FLUTICS_PUBLIC_URL).
func PublicShellURL(publicOrigin, wsSlug, appSlug string) string {
	return strings.TrimRight(publicOrigin, "/") + "/p/" + wsSlug + "/" + appSlug
}

// ContentPath is the content-origin base path for an app iframe (/w/{ws}/apps/{slug}).
func ContentPath(wsSlug, appSlug string) string {
	return "/w/" + wsSlug + "/apps/" + appSlug
}

// AppAPIBase is the scoped runtime API prefix (/api/v1/w/{ws}/apps/{slug}).
func AppAPIBase(publicOrigin, wsSlug, appSlug string) string {
	return strings.TrimRight(publicOrigin, "/") + "/api/v1/w/" + wsSlug + "/apps/" + appSlug
}
