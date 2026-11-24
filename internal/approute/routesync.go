package approute

import "strings"

// NormalizeAppSearch matches web/src/approute.ts.
func NormalizeAppSearch(search string) string {
	search = strings.TrimSpace(search)
	if search == "" {
		return ""
	}
	if strings.HasPrefix(search, "?") {
		return search
	}
	return "?" + search
}

// NormalizeAppPath matches web/src/approute.ts.
func NormalizeAppPath(path string) string {
	if path == "" || path == "/" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	return path
}

// SameAppRoute reports whether two in-app routes are equivalent.
func SameAppRoute(path1, search1, path2, search2 string) bool {
	return NormalizeAppPath(path1) == NormalizeAppPath(path2) &&
		NormalizeAppSearch(search1) == NormalizeAppSearch(search2)
}

// ShouldPostAppRoute is true when an iframe flutics:route should update the shell URL.
func ShouldPostAppRoute(appPath, appSearch, shellPathname, shellSearch, wsSlug, appSlug string, focus bool) bool {
	parsed, ok := Parse(shellPathname, wsSlug, appSlug)
	if !ok {
		return true
	}
	_ = focus // focus is encoded in pathname; Parse already reflects it
	curPath, curSearch := parsed.Path, NormalizeAppSearch(shellSearch)
	return !SameAppRoute(NormalizeAppPath(appPath), NormalizeAppSearch(appSearch), curPath, curSearch)
}

// ShouldSendAppNavigate is true when the shell should post flutics:navigate to the iframe.
// When hasLast is false, the shell has not yet synced the iframe to the current URL.
func ShouldSendAppNavigate(hasLast bool, lastPath, lastSearch, shellPathname, shellSearch, wsSlug, appSlug string) bool {
	parsed, ok := Parse(shellPathname, wsSlug, appSlug)
	if !ok {
		return false
	}
	nextPath, nextSearch := parsed.Path, NormalizeAppSearch(shellSearch)
	if !hasLast {
		return true
	}
	return !SameAppRoute(lastPath, lastSearch, nextPath, nextSearch)
}
