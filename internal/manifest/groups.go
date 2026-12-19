package manifest

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const (
	maxDeclaredGroups   = 10
	maxGroupNameLen     = 64
	maxGroupDescription = 200
)

var groupSlugClean = regexp.MustCompile(`[^a-z0-9]+`)

// GroupDecl is an operational org group an app or bundle expects to exist on the cell.
type GroupDecl struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// DeclaredGroupSlug is the org_groups.slug for a declared group name (core.Slugify equivalent).
func DeclaredGroupSlug(name string) string {
	s := groupSlugClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	return strings.Trim(s, "-")
}

var reservedDeclaredGroupSlugs = map[string]bool{
	"owner": true, "admin": true, "builder": true, "member": true, "viewer": true,
}

func declaredGroupHasControlChars(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ValidateDeclaredGroups checks a groups: list (manifest or bundle). pathPrefix is e.g. "groups".
func ValidateDeclaredGroups(pathPrefix string, groups []GroupDecl) []Issue {
	var issues []Issue
	appendErr := func(path, msg string, args ...any) {
		issues = append(issues, Issue{path, fmt.Sprintf(msg, args...)})
	}
	if len(groups) > maxDeclaredGroups {
		appendErr(pathPrefix, "must list at most %d groups", maxDeclaredGroups)
		return issues
	}
	seenSlug := map[string]int{}
	for i, g := range groups {
		p := fmt.Sprintf("%s[%d]", pathPrefix, i)
		name := strings.TrimSpace(g.Name)
		if name == "" {
			appendErr(p+".name", "is required")
			continue
		}
		if declaredGroupHasControlChars(name) {
			appendErr(p+".name", "must not contain control characters")
		}
		if len(name) > maxGroupNameLen {
			appendErr(p+".name", "max %d characters", maxGroupNameLen)
		}
		desc := g.Description
		if declaredGroupHasControlChars(desc) {
			appendErr(p+".description", "must not contain control characters")
		}
		if len(desc) > maxGroupDescription {
			appendErr(p+".description", "max %d characters", maxGroupDescription)
		}
		slug := DeclaredGroupSlug(name)
		if slug == "" {
			appendErr(p+".name", "must yield a non-empty slug")
			continue
		}
		if reservedDeclaredGroupSlugs[slug] {
			appendErr(p+".name", "reserved name (conflicts with a built-in role)")
		}
		if j, ok := seenSlug[slug]; ok {
			appendErr(p, "duplicate group (same slug as %s[%d])", pathPrefix, j)
		} else {
			seenSlug[slug] = i
		}
	}
	return issues
}

// MergeDeclaredGroups returns groups deduped by slug (first wins).
func MergeDeclaredGroups(parts ...[]GroupDecl) []GroupDecl {
	seen := map[string]bool{}
	var out []GroupDecl
	for _, gs := range parts {
		for _, g := range gs {
			slug := DeclaredGroupSlug(g.Name)
			if slug == "" || seen[slug] {
				continue
			}
			seen[slug] = true
			out = append(out, g)
		}
	}
	return out
}

// DeclaredGroupsError joins validation issues for parse/publish errors.
func DeclaredGroupsError(issues []Issue) error {
	if len(issues) == 0 {
		return nil
	}
	parts := make([]string, len(issues))
	for i, iss := range issues {
		parts[i] = iss.String()
	}
	return fmt.Errorf("%s", strings.Join(parts, "; "))
}
