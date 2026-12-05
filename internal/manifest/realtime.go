package manifest

import (
	"fmt"
	"strings"
	"time"
)

// CacheNamespace declares a server-written cache an app may read.
type CacheNamespace struct {
	Name  string `json:"name" yaml:"name"`
	TTL   string `json:"ttl" yaml:"ttl"`               // 1s to 24h
	Scope string `json:"scope,omitempty" yaml:"scope"` // user (default) | app
}

// Channel declares a realtime channel browsers may subscribe to.
type Channel struct {
	Name      string `json:"name" yaml:"name"`
	Key       bool   `json:"key,omitempty" yaml:"key"`             // one topic per key value
	Authorize string `json:"authorize,omitempty" yaml:"authorize"` // read-only SELECT that must return a row
	Require   string `json:"require,omitempty" yaml:"require"`     // workspace group slug
}

// Publish sends messages from an action. SQL runs under the app role in the
// action's transaction; every row (key, data) is one message.
type Publish struct {
	Channel string `json:"channel" yaml:"channel"`
	SQL     string `json:"sql" yaml:"sql"`
}

// CompiledPublish is a validated publish ready to execute.
type CompiledPublish struct {
	Publish *Publish
	SQL     string
	Params  []string
}

// CompiledChannel is a channel with its authorize query bound to parameters.
type CompiledChannel struct {
	Channel *Channel
	SQL     string // empty without authorize
	Params  []string
}

const (
	maxCacheNamespaces = 20
	maxChannels        = 20
	maxCacheTTL        = 24 * time.Hour
)

func validateLive(r *Result, m *Manifest, allowed map[string]bool, comp *Compiled) {
	if m.Kind == "dataset" && len(m.Cache)+len(m.Realtime) > 0 {
		r.err("kind", "datasets cannot declare cache or realtime")
	}
	if len(m.Cache) > maxCacheNamespaces {
		r.err("cache", "at most %d namespaces", maxCacheNamespaces)
	}
	seen := map[string]bool{}
	for _, c := range m.Cache {
		p := "cache." + c.Name
		if !identRe.MatchString(c.Name) {
			r.err(p+".name", "must be a lowercase identifier")
		}
		if seen[c.Name] {
			r.err(p, "duplicate namespace")
		}
		seen[c.Name] = true
		if d, err := time.ParseDuration(c.TTL); err != nil || d < time.Second || d > maxCacheTTL {
			r.err(p+".ttl", "is required, from 1s to 24h")
		}
		if c.Scope != "" && c.Scope != "user" && c.Scope != "app" {
			r.err(p+".scope", "must be user or app")
		}
	}
	if len(m.Realtime) > maxChannels {
		r.err("realtime", "at most %d channels", maxChannels)
	}
	for _, ch := range m.Realtime {
		p := "realtime." + ch.Name
		if !identRe.MatchString(ch.Name) {
			r.err(p+".name", "must be a lowercase identifier")
		}
		if comp.Channels[ch.Name] != nil {
			r.err(p, "duplicate channel")
		}
		cc := &CompiledChannel{Channel: ch}
		comp.Channels[ch.Name] = cc
		if ch.Require != "" && !slugRe.MatchString(ch.Require) {
			r.err(p+".require", "must be a workspace group slug like finance-approvers")
		}
		if strings.TrimSpace(ch.Authorize) == "" {
			if ch.Key {
				r.err(p+".authorize", "is required when key is true")
			}
			continue
		}
		declared := func(n string) bool { return n == "user_id" || n == "user_email" || ch.Key && n == "key" }
		typeOf := func(n string) string {
			if n == "user_id" {
				return "uuid"
			}
			return "text"
		}
		if rw, ok := compileSelect(r, p+".authorize", ch.Authorize, typeOf, declared, CheckSelect, allowed); ok {
			cc.SQL, cc.Params = rw.SQL, rw.Names
		}
	}
}

// validatePublishes compiles an action's publishes. vars are the transaction step variables.
func validatePublishes(r *Result, p string, a *Action, vars map[string]bool, allowed map[string]bool, comp *Compiled) {
	if len(a.Publishes) == 0 {
		return
	}
	if a.Kind == "call_webhook" {
		r.err(p+".publishes", "call_webhook actions have no transaction to publish from")
		return
	}
	typeOf, declared := actionBindings(a, vars)
	for i, pub := range a.Publishes {
		pp := fmt.Sprintf("%s.publishes[%d]", p, i)
		if comp.Channels[pub.Channel] == nil {
			r.err(pp+".channel", "%q is not declared in realtime", pub.Channel)
		}
		if rw, ok := compileSelect(r, pp+".sql", pub.SQL, typeOf, declared, CheckAssertSelect, allowed); ok {
			comp.Publishes[a.ID] = append(comp.Publishes[a.ID], &CompiledPublish{Publish: pub, SQL: rw.SQL, Params: rw.Names})
		}
	}
}
