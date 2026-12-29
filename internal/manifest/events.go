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
	Schema   []*Arg   `json:"schema,omitempty" yaml:"schema"`     // optional payload fields (Arg types)
}

// CompiledEmit is a validated emit ready to execute.
type CompiledEmit struct {
	Emit   *Emit
	SQL    string
	Params []string
	Schema []*Arg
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
	typeOf, declared := actionBindings(a, vars)
	for i, e := range a.Emits {
		ep := fmt.Sprintf("%s.emits[%d]", p, i)
		if !EventTypeRe.MatchString(e.Type) || !strings.HasPrefix(e.Type, m.Slug+".") {
			r.err(ep+".type", "must be %s.<name>.v<N>: an app only publishes under its own slug", m.Slug)
		}
		if rw, ok := compileSelect(r, ep+".sql", e.SQL, typeOf, declared, CheckAssertSelect, allowed); ok {
			comp.Emits[a.ID] = append(comp.Emits[a.ID], &CompiledEmit{Emit: e, SQL: rw.SQL, Params: rw.Names, Schema: EffectiveEmitSchema(e)})
		}
	}
}

// actionBindings types and resolves the :name placeholders of SQL that runs in an
// action's transaction. vars are the transaction step variables.
func actionBindings(a *Action, vars map[string]bool) (func(string) string, func(string) bool) {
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
	return typeOf, func(name string) bool { return argMap[name] != nil || vars[name] }
}

// compileSelect binds the placeholders of one manifest SELECT and checks it.
func compileSelect(r *Result, p, sql string, typeOf func(string) string, declared func(string) bool, check func(string, map[string]bool) error, allowed map[string]bool) (Rewritten, bool) {
	sql = strings.TrimRight(strings.TrimSpace(sql), "; \n\t")
	if sql == "" {
		r.err(p, "is required")
		return Rewritten{}, false
	}
	rw, err := RewritePlaceholders(sql, typeOf)
	if err != nil {
		r.err(p, "%v", err)
		return rw, false
	}
	for _, n := range rw.Names {
		if !declared(n) {
			r.err(p, "placeholder :%s is not declared in args", n)
		}
	}
	if err := check(rw.SQL, allowed); err != nil {
		r.err(p, "%v", err)
		return rw, false
	}
	return rw, true
}
