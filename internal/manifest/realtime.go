package manifest

import (
	"fmt"
	"strings"
	"time"
)

// CacheNamespace declares a server-written cache an app may read.
type CacheNamespace struct {
	Name string `json:"name" yaml:"name"`
	TTL  string `json:"ttl" yaml:"ttl"` // 1s to 24h
	// Shared entries are readable by everyone who can open the app; otherwise
	// each user has their own.
	Shared bool `json:"shared,omitempty" yaml:"shared"`
}

// CacheNamespace returns the declared namespace, or nil.
func (m *Manifest) CacheNamespace(name string) *CacheNamespace {
	for _, c := range m.Cache {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Channel declares a realtime channel browsers may subscribe to.
type Channel struct {
	Name      string `json:"name" yaml:"name"`
	Key       bool   `json:"key,omitempty" yaml:"key"`             // one topic per key value
	Authorize string `json:"authorize,omitempty" yaml:"authorize"` // read-only SELECT that must return a row
	Require   string `json:"require,omitempty" yaml:"require"`     // workspace group slug the subscriber must be in
}

// Channel returns the declared realtime channel, or nil.
func (m *Manifest) Channel(name string) *Channel {
	for _, c := range m.Realtime {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Publish sends messages from an action. SQL runs under the app role in the
// action's transaction; every row (key, data) is one message.
type Publish struct {
	Channel string `json:"channel" yaml:"channel"`
	SQL     string `json:"sql" yaml:"sql"`
}

// CacheWrite stores or deletes cache entries after an action commits. SQL runs
// under the app role in the action's transaction; every row (key, value) is one
// entry, and a null value deletes it.
type CacheWrite struct {
	Namespace string `json:"namespace" yaml:"namespace"`
	SQL       string `json:"sql" yaml:"sql"`
}

// CompiledAuthorize is a channel's validated authorize select.
type CompiledAuthorize struct {
	SQL    string
	Params []string
}

// CompiledPublish is a validated publish ready to execute.
type CompiledPublish struct {
	Channel string
	SQL     string
	Params  []string
}

// CompiledCacheWrite is a validated cache write ready to execute.
type CompiledCacheWrite struct {
	Namespace string
	SQL       string
	Params    []string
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
	}
	if len(m.Realtime) > maxChannels {
		r.err("realtime", "at most %d channels", maxChannels)
	}
	channels := map[string]bool{}
	for _, ch := range m.Realtime {
		p := "realtime." + ch.Name
		if !identRe.MatchString(ch.Name) {
			r.err(p+".name", "must be a lowercase identifier")
		}
		if channels[ch.Name] {
			r.err(p, "duplicate channel")
		}
		channels[ch.Name] = true
		if ch.Require != "" && !groupSlugRe.MatchString(ch.Require) {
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
			comp.Authorize[ch.Name] = &CompiledAuthorize{SQL: rw.SQL, Params: rw.Names}
		}
	}
}

// validatePublishes compiles an action's publishes. vars are the transaction step variables.
func validatePublishes(r *Result, p string, a *Action, m *Manifest, vars, allowed map[string]bool, comp *Compiled) {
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
		if m.Channel(pub.Channel) == nil {
			r.err(pp+".channel", "%q is not declared in realtime", pub.Channel)
		}
		if rw, ok := compileSelect(r, pp+".sql", pub.SQL, typeOf, declared, CheckAssertSelect, allowed); ok {
			comp.Publishes[a.ID] = append(comp.Publishes[a.ID], &CompiledPublish{Channel: pub.Channel, SQL: rw.SQL, Params: rw.Names})
		}
	}
}

// validateCaches compiles an action's cache writes. vars are the transaction step variables.
func validateCaches(r *Result, p string, a *Action, m *Manifest, vars, allowed map[string]bool, comp *Compiled) {
	if len(a.Caches) == 0 {
		return
	}
	if a.Kind == "call_webhook" {
		r.err(p+".caches", "call_webhook actions have no transaction to cache from")
		return
	}
	typeOf, declared := actionBindings(a, vars)
	for i, c := range a.Caches {
		cp := fmt.Sprintf("%s.caches[%d]", p, i)
		if m.CacheNamespace(c.Namespace) == nil {
			r.err(cp+".namespace", "%q is not declared in cache", c.Namespace)
		}
		if rw, ok := compileSelect(r, cp+".sql", c.SQL, typeOf, declared, CheckAssertSelect, allowed); ok {
			comp.Caches[a.ID] = append(comp.Caches[a.ID], &CompiledCacheWrite{Namespace: c.Namespace, SQL: rw.SQL, Params: rw.Names})
		}
	}
}
