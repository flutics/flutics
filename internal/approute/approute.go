// Package approute parses and builds Flutics shell URLs for embedded apps.
package approute

import (
	"strings"
)

// Parsed is the in-app route segment of a workspace app shell URL.
type Parsed struct {
	Focus  bool
	Path   string // always starts with /; "/" when empty
	Search string // includes leading ? when non-empty
}

// Parse extracts the app sub-path from a shell pathname like
// /w/{ws}/apps/{slug}/issue/MDW-42 or .../focus/issue/MDW-42.
func Parse(pathname, wsSlug, appSlug string) (Parsed, bool) {
	prefix := "/w/" + wsSlug + "/apps/" + appSlug
	if !strings.HasPrefix(pathname, prefix) {
		return Parsed{}, false
	}
	rest := strings.TrimPrefix(pathname, prefix)
	if rest == "" {
		return Parsed{Path: "/"}, true
	}
	if !strings.HasPrefix(rest, "/") {
		return Parsed{}, false
	}
	focus := false
	if rest == "/focus" {
		return Parsed{Focus: true, Path: "/"}, true
	}
	if strings.HasPrefix(rest, "/focus/") {
		focus = true
		rest = rest[len("/focus"):]
		if rest == "" {
			rest = "/"
		}
	}
	path := rest
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return Parsed{}, false
	}
	return Parsed{Focus: focus, Path: path}, true
}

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
