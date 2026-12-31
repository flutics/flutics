package manifest

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type rawManifest struct {
	Manifest       int                       `yaml:"manifest"`
	Kind           string                    `yaml:"kind"`
	Name           string                    `yaml:"name"`
	Slug           string                    `yaml:"slug"`
	Description    string                    `yaml:"description"`
	Labels         map[string]LocalizedLabel `yaml:"labels"`
	Workspace      string                    `yaml:"workspace"`
	Category       string                    `yaml:"category"`
	Color          string                    `yaml:"color"`
	Version        string                    `yaml:"version"`
	Toolchain      string                    `yaml:"toolchain"`
	Agent          string                    `yaml:"agent"`
	Owners         []string                  `yaml:"owners"`
	Connections    yaml.Node                 `yaml:"connections"`
	Sequences      []Sequence                `yaml:"sequences"`
	StateMachines  yaml.Node                 `yaml:"state_machines"`
	Tables         yaml.Node                 `yaml:"tables"`
	Queries        []rawQuery
	Actions        []rawAction
	Exports        []rawExport       `yaml:"exports"`
	Imports        []string          `yaml:"imports"`
	Subscribes     []*Subscription   `yaml:"subscribes"`
	Schedules      []*Schedule       `yaml:"schedules"`
	Links          map[string]string `yaml:"links"`
	Search         *Search           `yaml:"search"`
	Cache          []*CacheNamespace `yaml:"cache"`
	Realtime       []*Channel        `yaml:"realtime"`
	Uploads        *Uploads          `yaml:"uploads"`
	Access         Access            `yaml:"access"`
	Permissions    []string          `yaml:"permissions"`
	Secrets        []*SecretRef      `yaml:"secrets"`
	Groups         []GroupDecl       `yaml:"groups"`
	Semantic       yaml.Node         `yaml:"semantic"`
	EmailTemplates []*EmailTemplate  `yaml:"email_templates"`
	Integrations   []*Integration    `yaml:"integrations"`
}

type rawExport struct {
	Name        string    `yaml:"name"`
	Kind        string    `yaml:"kind"`
	Description string    `yaml:"description"`
	Visibility  string    `yaml:"visibility"`
	ShareWith   []string  `yaml:"share_with"`
	SQL         string    `yaml:"sql"`
	Columns     yaml.Node `yaml:"columns"`
}

type rawTable struct {
	RenameFrom     string     `yaml:"rename_from"`
	Migrate        []string   `yaml:"migrate"`
	PostMigrate    []string   `yaml:"post_migrate"`
	Hooks          []string   `yaml:"hooks"`
	Visibility     string     `yaml:"visibility"`
	ShareWith      []string   `yaml:"share_with"`
	Columns        yaml.Node  `yaml:"columns"`
	Indexes        [][]string `yaml:"indexes"`
	RLS            RLS        `yaml:"rls"`
	AllowExternal  bool       `yaml:"allow_external"`
	AllowAnonymous bool       `yaml:"allow_anonymous"`
}

type rawQuery struct {
	ID             string     `yaml:"id"`
	Description    string     `yaml:"description"`
	Agent          yaml.Node  `yaml:"agent"`
	SQL            string     `yaml:"sql"`
	Aggregate      *Aggregate `yaml:"aggregate"`
	Connection     string     `yaml:"connection"`
	Role           string     `yaml:"role"`
	Warehouse      string     `yaml:"warehouse"`
	Database       string     `yaml:"database"`
	Schema         string     `yaml:"schema"`
	Require        string     `yaml:"require"`
	Args           yaml.Node  `yaml:"args"`
	RateLimit      string     `yaml:"rate_limit"`
	Limits         *Limits    `yaml:"limits"`
	AllowExternal  bool       `yaml:"allow_external"`
	AllowAnonymous bool       `yaml:"allow_anonymous"`
}

type rawAction struct {
	ID             string             `yaml:"id"`
	Description    string             `yaml:"description"`
	Agent          yaml.Node          `yaml:"agent"`
	Kind           string             `yaml:"kind"`
	Connection     string             `yaml:"connection"`
	Table          string             `yaml:"table"`
	Key            []string           `yaml:"key"`
	Upsert         bool               `yaml:"upsert"`
	Args           yaml.Node          `yaml:"args"`
	RateLimit      string             `yaml:"rate_limit"`
	Limits         *ActionLimits      `yaml:"limits"`
	AllowExternal  bool               `yaml:"allow_external"`
	AllowAnonymous bool               `yaml:"allow_anonymous"`
	AllowShared    bool               `yaml:"allow_shared"`
	Request        *WebhookRequest    `yaml:"request"`
	Require        string             `yaml:"require"`
	Assertions     []*Assertion       `yaml:"assertions"`
	Mutations      []*Mutation        `yaml:"mutations"`
	Audit          *ActionAudit       `yaml:"audit"`
	AfterCommit    []*AfterCommitStep `yaml:"after_commit"`
	Emits          []*Emit            `yaml:"emits"`
	Publishes      []*Publish         `yaml:"publishes"`
	Caches         []*CacheWrite      `yaml:"caches"`
	Queue          bool               `yaml:"queue"`
	Hook           *ActionHook        `yaml:"hook"`
}

// ParseError is returned for YAML that cannot be decoded at all.
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

func eachMapping(n *yaml.Node, path string, allowed map[string]bool, fn func(key string, v *yaml.Node) error) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "") {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return &ParseError{fmt.Sprintf("%s: expected a mapping (line %d)", path, n.Line)}
	}
	if allowed != nil {
		if err := strictMappingKeys(n, path, allowed); err != nil {
			return err
		}
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if err := fn(n.Content[i].Value, n.Content[i+1]); err != nil {
			return err
		}
	}
	return nil
}

func decodeColumn(name string, v *yaml.Node, path string) (*Column, error) {
	c := &Column{Name: name}
	if v.Kind == yaml.ScalarNode {
		c.Type = v.Value
		return c, nil
	}
	if err := v.Decode(c); err != nil {
		return nil, &ParseError{fmt.Sprintf("%s.%s: %v", path, name, err)}
	}
	c.Name = name
	return c, nil
}

func decodeArgs(n *yaml.Node, path string) ([]*Arg, error) {
	args := []*Arg{}
	err := eachMapping(n, path, nil, func(k string, v *yaml.Node) error {
		a := &Arg{Name: k}
		if v.Kind == yaml.ScalarNode {
			a.Type = v.Value
		} else if err := v.Decode(a); err != nil {
			return &ParseError{fmt.Sprintf("%s.%s: %v", path, k, err)}
		}
		a.Name = k
		if a.Required {
			a.Optional = false
		}
		args = append(args, a)
		return nil
	})
	return args, err
}

// decodeAgent accepts agent: true|false or agent: {enabled: true, confirm: true}.
// The second result is the confirmation flag (actions only).
func decodeAgent(n *yaml.Node, path string) (*bool, bool, error) {
	if n == nil || n.Kind == 0 || (n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "")) {
		return nil, false, nil
	}
	switch n.Kind {
	case yaml.ScalarNode:
		var v bool
		if err := n.Decode(&v); err != nil {
			return nil, false, &ParseError{fmt.Sprintf("%s: must be true or false", path)}
		}
		return &v, false, nil
	case yaml.MappingNode:
		var spec struct {
			Enabled *bool `yaml:"enabled"`
			Confirm bool  `yaml:"confirm"`
		}
		if err := strictMappingKeys(n, path, map[string]bool{"enabled": true, "confirm": true}); err != nil {
			return nil, false, err
		}
		if err := n.Decode(&spec); err != nil {
			return nil, false, &ParseError{fmt.Sprintf("%s: %v", path, err)}
		}
		return spec.Enabled, spec.Confirm, nil
	default:
		return nil, false, &ParseError{fmt.Sprintf("%s: must be true, false or {enabled, confirm} (line %d)", path, n.Line)}
	}
}

// Parse decodes flutics.yaml into the normalized Manifest form. It performs no
// semantic validation; call Validate for that.
func Parse(src []byte) (*Manifest, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, &ParseError{"invalid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	if len(doc.Content) == 0 {
		return nil, &ParseError{"empty manifest"}
	}
	root := doc.Content[0]
	if err := strictParse(root); err != nil {
		return nil, err
	}
	var raw rawManifest
	var err error
	if err = root.Decode(&raw); err != nil {
		return nil, &ParseError{"invalid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	m := &Manifest{
		Manifest: raw.Manifest, Kind: raw.Kind, Name: raw.Name, Slug: raw.Slug, Description: strings.TrimSpace(raw.Description), Labels: raw.Labels,
		Workspace: raw.Workspace, Category: raw.Category, Color: raw.Color, Version: raw.Version, Toolchain: raw.Toolchain, Agent: raw.Agent,
		Owners: raw.Owners, Connections: []*Connection{}, Imports: raw.Imports, Subscribes: raw.Subscribes, Schedules: raw.Schedules, Links: raw.Links, Search: raw.Search, Cache: raw.Cache, Realtime: raw.Realtime, Uploads: raw.Uploads, Access: raw.Access, Permissions: raw.Permissions,
		Sequences: raw.Sequences, Tables: []*Table{}, Queries: []*Query{}, Actions: []*Action{},
		Secrets: raw.Secrets, Groups: raw.Groups, EmailTemplates: raw.EmailTemplates,
		Integrations: raw.Integrations,
	}
	if m.Kind == "" {
		m.Kind = "app"
	}
	if m.Semantic, err = parseSemantic(&raw.Semantic); err != nil {
		return nil, err
	}
	if conns, err := decodeConnections(&raw.Connections); err != nil {
		return nil, err
	} else {
		m.Connections = conns
	}
	err = eachMapping(&raw.Tables, "tables", nil, func(name string, v *yaml.Node) error {
		var rt rawTable
		if err := v.Decode(&rt); err != nil {
			return &ParseError{fmt.Sprintf("tables.%s: %v", name, err)}
		}
		t := &Table{Name: name, RenameFrom: rt.RenameFrom, Migrate: rt.Migrate, PostMigrate: rt.PostMigrate, Hooks: rt.Hooks, Visibility: rt.Visibility, ShareWith: rt.ShareWith, Indexes: rt.Indexes, RLS: rt.RLS,
			AllowExternal: rt.AllowExternal, AllowAnonymous: rt.AllowAnonymous, Columns: []*Column{}}
		if err := eachMapping(&rt.Columns, "tables."+name+".columns", nil, func(cn string, cv *yaml.Node) error {
			c, err := decodeColumn(cn, cv, "tables."+name+".columns")
			if err != nil {
				return err
			}
			t.Columns = append(t.Columns, c)
			return nil
		}); err != nil {
			return err
		}
		m.Tables = append(m.Tables, t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if sms, err := decodeStateMachines(&raw.StateMachines); err != nil {
		return nil, err
	} else {
		m.StateMachines = sms
	}
	for i, rq := range raw.Queries {
		args, err := decodeArgs(&rq.Args, fmt.Sprintf("queries[%d].args", i))
		if err != nil {
			return nil, err
		}
		agent, _, err := decodeAgent(&rq.Agent, fmt.Sprintf("queries[%d].agent", i))
		if err != nil {
			return nil, err
		}
		if rq.Aggregate != nil && strings.TrimSpace(rq.SQL) != "" {
			return nil, &ParseError{fmt.Sprintf("queries[%d]: aggregate cannot be combined with sql", i)}
		}
		m.Queries = append(m.Queries, &Query{ID: rq.ID, Description: rq.Description, Agent: agent, SQL: strings.TrimSpace(rq.SQL), Aggregate: rq.Aggregate, Connection: rq.Connection,
			Role: rq.Role, Warehouse: rq.Warehouse, Database: rq.Database, Schema: rq.Schema, Require: rq.Require,
			Args: args, RateLimit: rq.RateLimit, Limits: rq.Limits, AllowExternal: rq.AllowExternal, AllowAnonymous: rq.AllowAnonymous})
	}
	for i, ra := range raw.Actions {
		args, err := decodeArgs(&ra.Args, fmt.Sprintf("actions[%d].args", i))
		if err != nil {
			return nil, err
		}
		agent, confirm, err := decodeAgent(&ra.Agent, fmt.Sprintf("actions[%d].agent", i))
		if err != nil {
			return nil, err
		}
		m.Actions = append(m.Actions, &Action{ID: ra.ID, Description: ra.Description, Agent: agent, AgentConfirm: confirm, Kind: ra.Kind, Connection: ra.Connection, Table: ra.Table, Key: ra.Key,
			Upsert: ra.Upsert, Args: args, RateLimit: ra.RateLimit, Limits: ra.Limits, Request: ra.Request, Require: ra.Require,
			AllowExternal: ra.AllowExternal, AllowAnonymous: ra.AllowAnonymous, AllowShared: ra.AllowShared,
			Assertions: ra.Assertions, Mutations: ra.Mutations, Audit: ra.Audit, AfterCommit: ra.AfterCommit, Emits: ra.Emits, Publishes: ra.Publishes, Caches: ra.Caches, Queue: ra.Queue, Hook: ra.Hook})
	}
	m.Exports = []*Export{}
	for i, re := range raw.Exports {
		e := &Export{Name: re.Name, Kind: re.Kind, Description: re.Description, Visibility: re.Visibility, ShareWith: re.ShareWith,
			SQL: strings.TrimSpace(re.SQL), Columns: []*Column{}}
		if e.Kind == "" {
			if e.SQL != "" {
				e.Kind = "view"
			} else {
				e.Kind = "action"
			}
		}
		if e.Visibility == "" {
			e.Visibility = Protected
		}
		path := fmt.Sprintf("exports[%d].columns", i)
		if err := eachMapping(&re.Columns, path, nil, func(cn string, cv *yaml.Node) error {
			c, err := decodeColumn(cn, cv, path)
			if err != nil {
				return err
			}
			e.Columns = append(e.Columns, c)
			return nil
		}); err != nil {
			return nil, err
		}
		m.Exports = append(m.Exports, e)
	}
	return m, nil
}

// decodeConnections accepts a list of {name, kind} mappings or bare names
// (shorthand for kind snowflake, the only external kind).
func decodeConnections(n *yaml.Node) ([]*Connection, error) {
	out := []*Connection{}
	if n == nil || n.Kind == 0 || (n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "")) {
		return out, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, &ParseError{fmt.Sprintf("connections: expected a list (line %d)", n.Line)}
	}
	for i, it := range n.Content {
		c := &Connection{}
		switch it.Kind {
		case yaml.ScalarNode:
			c.Name = it.Value
		case yaml.MappingNode:
			if err := it.Decode(c); err != nil {
				return nil, &ParseError{fmt.Sprintf("connections[%d]: %v", i, err)}
			}
		default:
			return nil, &ParseError{fmt.Sprintf("connections[%d]: expected a name or {name, kind} (line %d)", i, it.Line)}
		}
		if c.Kind == "" {
			c.Kind = "snowflake"
		}
		out = append(out, c)
	}
	return out, nil
}

func decodeStateMachines(n *yaml.Node) ([]StateMachine, error) {
	out := []StateMachine{}
	err := eachMapping(n, "state_machines", nil, func(name string, v *yaml.Node) error {
		sm := StateMachine{ID: name}
		if err := v.Decode(&sm); err != nil {
			return &ParseError{fmt.Sprintf("state_machines.%s: %v", name, err)}
		}
		sm.ID = name
		out = append(out, sm)
		return nil
	})
	return out, err
}

// FromJSON loads a stored, normalized manifest.
func FromJSON(b []byte) (*Manifest, error) {
	m := &Manifest{}
	if err := json.Unmarshal(b, m); err != nil {
		return nil, err
	}
	return m, nil
}

var importRe = regexp.MustCompile(`^([a-z][a-z0-9-]{1,48}[a-z0-9])\.([a-z][a-z0-9_]{0,62})$`)

// ParseImport splits "<app-slug>.<export_id>".
func ParseImport(s string) (ImportRef, bool) {
	mm := importRe.FindStringSubmatch(strings.TrimSpace(s))
	if mm == nil {
		return ImportRef{}, false
	}
	return ImportRef{App: mm[1], Export: mm[2]}, true
}
