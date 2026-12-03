package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

// Emit records business events in the action's transaction. SQL runs under the
// app role after the mutations; every row (subject, correlation_id, data and an
// optional dedupe_key) is one event. No row, no event.
type Emit struct {
	Type     string   `json:"type" yaml:"type"`                   // <app slug>.<name>.v<N>
	SQL      string   `json:"sql" yaml:"sql"`                     // single SELECT; :name binds action args
	Required []string `json:"required,omitempty" yaml:"required"` // data keys that must be present
}

// CompiledEmit is a validated emit ready to execute.
type CompiledEmit struct {
	Emit   *Emit
	SQL    string
	Params []string
}

// EventTypeRe is an event type: publisher slug, name and version.
var EventTypeRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]\.[a-z][a-z0-9_]{0,62}\.v[1-9][0-9]{0,3}$`)

// validateEmits compiles an action's emits. vars are the transaction step variables.
func validateEmits(r *Result, p string, a *Action, m *Manifest, vars map[string]bool, allowed map[string]bool, comp *Compiled) {
	if len(a.Emits) == 0 {
		return
	}
	if a.Kind == "call_webhook" {
		r.err(p+".emits", "call_webhook actions have no transaction to emit from")
		return
	}
	argMap := map[string]*Arg{}
	for _, ar := range a.Args {
		argMap[ar.Name] = ar
	}
	typeOf := func(name string) string {
		switch {
		case vars[name] && name == "now":
			return "timestamptz"
		case vars[name] && name == "today":
			return "date"
		case argMap[name] != nil && !vars[name]:
			return ArgPGType(argMap[name].Type)
		}
		return "text"
	}
	for i, e := range a.Emits {
		ep := fmt.Sprintf("%s.emits[%d]", p, i)
		if !EventTypeRe.MatchString(e.Type) || !strings.HasPrefix(e.Type, m.Slug+".") {
			r.err(ep+".type", "must be %s.<name>.v<N>: an app only publishes under its own slug", m.Slug)
		}
		if strings.TrimSpace(e.SQL) == "" {
			r.err(ep+".sql", "is required")
			continue
		}
		rw, err := RewritePlaceholders(strings.TrimRight(strings.TrimSpace(e.SQL), "; \n\t"), typeOf)
		if err != nil {
			r.err(ep+".sql", "%v", err)
			continue
		}
		for _, n := range rw.Names {
			if argMap[n] == nil && !vars[n] {
				r.err(ep+".sql", "placeholder :%s is not declared in args", n)
			}
		}
		if err := CheckAssertSelect(rw.SQL, allowed); err != nil {
			r.err(ep+".sql", "%v", err)
			continue
		}
		comp.Emits[a.ID] = append(comp.Emits[a.ID], &CompiledEmit{Emit: e, SQL: rw.SQL, Params: rw.Names})
	}
}
