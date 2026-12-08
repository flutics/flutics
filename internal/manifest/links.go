package manifest

import "strings"

// Search joins an app to the workspace-wide search. The query takes a text
// argument q and returns rows with type, id, title and optionally subtitle.
type Search struct {
	Query string `json:"query" yaml:"query"`
}

const maxLinks = 50

func validateLinksSearch(r *Result, m *Manifest) {
	if len(m.Links) > maxLinks {
		r.err("links", "at most %d links", maxLinks)
	}
	for typ, route := range m.Links {
		p := "links." + typ
		if !scheduleNameRe.MatchString(typ) {
			r.err(p, "record type must match %s", scheduleNameRe)
		}
		if !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || strings.Count(route, "{id}") != 1 {
			r.err(p, "route must start with / and contain {id} once")
		}
	}
	if m.Search == nil {
		return
	}
	for _, q := range m.Queries {
		if q.ID != m.Search.Query {
			continue
		}
		for _, a := range q.Args {
			if a.Name == "q" && a.Source == "" && a.Type == "text" {
				return
			}
		}
		r.err("search.query", "query %q needs a text argument q (no source)", q.ID)
		return
	}
	r.err("search.query", "unknown query %q", m.Search.Query)
}
