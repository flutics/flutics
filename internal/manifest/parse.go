package manifest

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type rawManifest struct {
	Manifest    int       `yaml:"manifest"`
	Kind        string    `yaml:"kind"`
	Name        string    `yaml:"name"`
	Slug        string    `yaml:"slug"`
	Description string    `yaml:"description"`
	Workspace   string    `yaml:"workspace"`
	Category    string    `yaml:"category"`
	Color       string    `yaml:"color"`
	Version     string    `yaml:"version"`
	Toolchain   string    `yaml:"toolchain"`
	Owners      []string  `yaml:"owners"`
	Connections []string  `yaml:"connections"`
	Tables      yaml.Node `yaml:"tables"`
	Queries     []rawQuery
	Actions     []rawAction
	Exports     []rawExport     `yaml:"exports"`
	Imports     []string        `yaml:"imports"`
	Events      yaml.Node       `yaml:"events"`
	Automations []rawAutomation `yaml:"automations"`
}

type rawAutomation struct {
	ID      string        `yaml:"id"`
	On      string        `yaml:"on"`
	From    string        `yaml:"from"`
	Run     AutomationRun `yaml:"run"`
	Retries *int          `yaml:"retries"`
}

type rawEvent struct {
	Description string    `yaml:"description"`
	Visibility  string    `yaml:"visibility"`
	ShareWith   []string  `yaml:"share_with"`
	Payload     yaml.Node `yaml:"payload"`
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
	Visibility string     `yaml:"visibility"`
	ShareWith  []string   `yaml:"share_with"`
	Columns    yaml.Node  `yaml:"columns"`
	Indexes    [][]string `yaml:"indexes"`
	RLS        RLS        `yaml:"rls"`
	Checks     []*Check   `yaml:"checks"`
}

type rawQuery struct {
	ID          string    `yaml:"id"`
	Description string    `yaml:"description"`
	SQL         string    `yaml:"sql"`
	Connection  string    `yaml:"connection"`
	Args        yaml.Node `yaml:"args"`
	RateLimit   string    `yaml:"rate_limit"`
	Cache       string    `yaml:"cache"`
	Limits      *Limits   `yaml:"limits"`
}

type rawAction struct {
	ID          string          `yaml:"id"`
	Description string          `yaml:"description"`
	Kind        string          `yaml:"kind"`
	Table       string          `yaml:"table"`
	Key         []string        `yaml:"key"`
	Upsert      bool            `yaml:"upsert"`
	Args        yaml.Node       `yaml:"args"`
	RateLimit   string          `yaml:"rate_limit"`
	Request     *WebhookRequest `yaml:"request"`
	Steps       []*ActionStep   `yaml:"steps"`
	Emit        yaml.Node       `yaml:"emit"`
}

// ParseError is returned for YAML that cannot be decoded at all.
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

func eachMapping(n *yaml.Node, path string, fn func(key string, v *yaml.Node) error) error {
	if n == nil || n.Kind == 0 {
		return nil
	}
	if n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "") {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return &ParseError{fmt.Sprintf("%s: expected a mapping (line %d)", path, n.Line)}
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
	err := eachMapping(n, path, func(k string, v *yaml.Node) error {
		a := &Arg{Name: k}
		if v.Kind == yaml.ScalarNode {
			a.Type = v.Value
		} else if err := v.Decode(a); err != nil {
			return &ParseError{fmt.Sprintf("%s.%s: %v", path, k, err)}
		}
		a.Name = k
		args = append(args, a)
		return nil
	})
	return args, err
}

// Parse decodes meadow.yaml into the normalized Manifest form. It performs no
// semantic validation; call Validate for that.
func Parse(src []byte) (*Manifest, error) {
	var raw rawManifest
	if err := yaml.Unmarshal(src, &raw); err != nil {
		return nil, &ParseError{"invalid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")}
	}
	m := &Manifest{
		Manifest: raw.Manifest, Kind: raw.Kind, Name: raw.Name, Slug: raw.Slug, Description: strings.TrimSpace(raw.Description),
		Workspace: raw.Workspace, Category: raw.Category, Color: raw.Color, Version: raw.Version, Toolchain: raw.Toolchain,
		Owners: raw.Owners, Connections: raw.Connections, Imports: raw.Imports,
		Tables: []*Table{}, Queries: []*Query{}, Actions: []*Action{},
	}
	if m.Kind == "" {
		m.Kind = "app"
	}
	err := eachMapping(&raw.Tables, "tables", func(name string, v *yaml.Node) error {
		var rt rawTable
		if err := v.Decode(&rt); err != nil {
			return &ParseError{fmt.Sprintf("tables.%s: %v", name, err)}
		}
		t := &Table{Name: name, Visibility: rt.Visibility, ShareWith: rt.ShareWith, Indexes: rt.Indexes, RLS: rt.RLS, Columns: []*Column{}, Checks: rt.Checks}
		if err := eachMapping(&rt.Columns, "tables."+name+".columns", func(cn string, cv *yaml.Node) error {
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
	for i, rq := range raw.Queries {
		args, err := decodeArgs(&rq.Args, fmt.Sprintf("queries[%d].args", i))
		if err != nil {
			return nil, err
		}
		m.Queries = append(m.Queries, &Query{ID: rq.ID, Description: rq.Description, SQL: strings.TrimSpace(rq.SQL), Connection: rq.Connection,
			Args: args, RateLimit: rq.RateLimit, Cache: rq.Cache, Limits: rq.Limits})
	}
	for i, ra := range raw.Actions {
		args, err := decodeArgs(&ra.Args, fmt.Sprintf("actions[%d].args", i))
		if err != nil {
			return nil, err
		}
		emits, err := decodeEmit(&ra.Emit, fmt.Sprintf("actions[%d].emit", i))
		if err != nil {
			return nil, err
		}
		m.Actions = append(m.Actions, &Action{ID: ra.ID, Description: ra.Description, Kind: ra.Kind, Table: ra.Table, Key: ra.Key,
			Upsert: ra.Upsert, Args: args, RateLimit: ra.RateLimit, Request: ra.Request, Steps: ra.Steps, Emit: emits})
	}
	if err := eachMapping(&raw.Events, "events", func(name string, v *yaml.Node) error {
		var re rawEvent
		if v.Kind == yaml.ScalarNode && v.Value != "" && v.Tag != "!!null" {
			re.Description = v.Value
		} else if v.Kind != yaml.ScalarNode {
			if err := v.Decode(&re); err != nil {
				return &ParseError{fmt.Sprintf("events.%s: %v", name, err)}
			}
		}
		payload, err := decodeArgs(&re.Payload, "events."+name+".payload")
		if err != nil {
			return err
		}
		m.Events = append(m.Events, &EventDef{Name: name, Description: re.Description, Visibility: re.Visibility, ShareWith: re.ShareWith, Payload: payload})
		return nil
	}); err != nil {
		return nil, err
	}
	for _, ra := range raw.Automations {
		m.Automations = append(m.Automations, &Automation{ID: ra.ID, On: strings.TrimSpace(ra.On), From: ra.From, Run: ra.Run, Retries: ra.Retries})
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
		if err := eachMapping(&re.Columns, path, func(cn string, cv *yaml.Node) error {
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

// decodeEmit accepts `emit: deal.won`, `emit: {event: deal.won, payload: {...}}` or a list of either.
func decodeEmit(n *yaml.Node, path string) ([]*Emit, error) {
	if n == nil || n.Kind == 0 || (n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "")) {
		return nil, nil
	}
	one := func(x *yaml.Node) (*Emit, error) {
		if x.Kind == yaml.ScalarNode {
			return &Emit{Event: strings.TrimSpace(x.Value)}, nil
		}
		e := &Emit{}
		if err := x.Decode(e); err != nil {
			return nil, &ParseError{fmt.Sprintf("%s: %v", path, err)}
		}
		return e, nil
	}
	if n.Kind == yaml.SequenceNode {
		out := []*Emit{}
		for _, x := range n.Content {
			e, err := one(x)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	}
	e, err := one(n)
	if err != nil {
		return nil, err
	}
	return []*Emit{e}, nil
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
