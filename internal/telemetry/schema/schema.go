// Package schema defines the telemetry ping (version 1) shared by
// flutics-server (sender) and flutics-cloud (collector). It has no
// dependencies so the collector builds without the rest of Flutics.
//
// Every field is listed in README.md ("Telemetry"). The payload is anonymous
// and aggregate: no emails, names, hostnames, IP addresses, app or workspace
// names, SQL, data or secrets. Counts are bucketed.
package schema

import (
	"errors"
	"fmt"
	"regexp"
)

// Version is the payload schema version.
const Version = 1

// Ping is what an installation sends.
type Ping struct {
	Schema         int        `json:"schema"`
	InstallationID string     `json:"installation_id"` // random UUID stored in the installation's database
	Version        string     `json:"version"`         // Flutics release
	Edition        string     `json:"edition"`         // self_hosted | managed | cell (optional)
	GoVersion      string     `json:"go_version"`
	OS             string     `json:"os"`
	Arch           string     `json:"arch"`
	Deployment     Deployment `json:"deployment"`
	Counts         Counts     `json:"counts"`
	Features       Features   `json:"features"`
}

// Deployment describes how Flutics runs.
type Deployment struct {
	Container string `json:"container"`  // none | docker | kubernetes | ecs
	Instances int    `json:"instances"`  // server processes seen in the last 2 minutes
	Storage   string `json:"storage"`    // local | s3
	RateLimit string `json:"rate_limit"` // memory | postgres | redis
	Events    string `json:"events"`     // postgres-outbox | inprocess
	Postgres  string `json:"postgres"`   // server major version, e.g. "17"
}

// Counts are bucketed (see Buckets).
type Counts struct {
	Workspaces    string `json:"workspaces"`
	Users         string `json:"users"`
	Apps          string `json:"apps"`
	PublishedApps string `json:"published_apps"`
	Queries24h    string `json:"queries_24h"`
	Actions24h    string `json:"actions_24h"`
}

// Features in use (booleans only).
type Features struct {
	SSO       bool `json:"sso"`
	SCIM      bool `json:"scim"`
	Snowflake bool `json:"snowflake"`
}

// Buckets are the allowed count values.
var Buckets = []string{"0", "1-9", "10-99", "100-999", "1000-9999", "10000-99999", "100000+"}

// Bucket maps a count to its bucket.
func Bucket(n int64) string {
	switch {
	case n <= 0:
		return "0"
	case n < 10:
		return "1-9"
	case n < 100:
		return "10-99"
	case n < 1000:
		return "100-999"
	case n < 10000:
		return "1000-9999"
	case n < 100000:
		return "10000-99999"
	}
	return "100000+"
}

var (
	uuidRe    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	versionRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]{1,40})?$`)
	tokenRe   = regexp.MustCompile(`^[a-z0-9_.-]{1,24}$`)
	pgRe      = regexp.MustCompile(`^[0-9]{1,3}$`)
)

func oneOf(field, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s: unexpected value", field)
}

// Validate checks a ping strictly; anything unexpected is rejected.
func (p *Ping) Validate() error {
	if p.Schema != Version {
		return fmt.Errorf("schema: unsupported version %d", p.Schema)
	}
	if !uuidRe.MatchString(p.InstallationID) {
		return errors.New("installation_id: must be a lowercase UUID")
	}
	if !versionRe.MatchString(p.Version) {
		return errors.New("version: must be semver")
	}
	if p.Edition != "" {
		if err := oneOf("edition", p.Edition, "self_hosted", "managed", "cell"); err != nil {
			return err
		}
	}
	for f, v := range map[string]string{"go_version": p.GoVersion, "os": p.OS, "arch": p.Arch} {
		if !tokenRe.MatchString(v) {
			return fmt.Errorf("%s: invalid", f)
		}
	}
	d := p.Deployment
	if err := oneOf("deployment.container", d.Container, "none", "docker", "kubernetes", "ecs"); err != nil {
		return err
	}
	if d.Instances < 0 || d.Instances > 10000 {
		return errors.New("deployment.instances: out of range")
	}
	if err := oneOf("deployment.storage", d.Storage, "local", "s3", "postgres"); err != nil {
		return err
	}
	if err := oneOf("deployment.rate_limit", d.RateLimit, "memory", "postgres", "redis"); err != nil {
		return err
	}
	if err := oneOf("deployment.events", d.Events, "postgres-outbox", "inprocess", "none"); err != nil {
		return err
	}
	if d.Postgres != "" && !pgRe.MatchString(d.Postgres) {
		return errors.New("deployment.postgres: invalid")
	}
	c := p.Counts
	for f, v := range map[string]string{"workspaces": c.Workspaces, "users": c.Users, "apps": c.Apps, "published_apps": c.PublishedApps,
		"queries_24h": c.Queries24h, "actions_24h": c.Actions24h} {
		if err := oneOf("counts."+f, v, Buckets...); err != nil {
			return err
		}
	}
	return nil
}
