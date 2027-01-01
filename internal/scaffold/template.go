package scaffold

import (
	"fmt"
	"sort"
	"strings"
)

var optionalTemplates = map[string]struct {
	manifest string
	main     string
}{
	"approvals": {approvalsManifestTmpl, approvalsMainTmpl},
	"dashboard": {dashboardManifestTmpl, dashboardMainTmpl},
	"inbox":     {inboxManifestTmpl, inboxMainTmpl},
}

// TemplateNames lists optional starter templates (default init omits --template).
func TemplateNames() []string {
	names := make([]string, 0, len(optionalTemplates))
	for n := range optionalTemplates {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func templateContent(name string) (manifest, main string, err error) {
	if name == "" {
		return manifestTmpl, mainTmpl, nil
	}
	t, ok := optionalTemplates[name]
	if !ok {
		return "", "", fmt.Errorf("unknown template %q; valid: %s", name, strings.Join(TemplateNames(), ", "))
	}
	return t.manifest, t.main, nil
}
