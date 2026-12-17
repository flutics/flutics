package core

// ResolveMarketplaceAutoUpdate picks the effective on/off setting and which
// level supplied it (app, workspace, or global org default).
func ResolveMarketplaceAutoUpdate(app, workspace, global string) (effective, source string) {
	switch app {
	case "on":
		return "on", "app"
	case "off":
		return "off", "app"
	}
	switch workspace {
	case "on":
		return "on", "workspace"
	case "off":
		return "off", "workspace"
	}
	if global == "on" {
		return "on", "global"
	}
	return "off", "global"
}
