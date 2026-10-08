// Package manifest parses, validates and plans Meadow app manifests (meadow.yaml).
// The same package is used by the API server, the CLI and the MCP server so that
// validation results are identical everywhere.
package manifest

import "strings"

// Manifest is the normalized form of meadow.yaml. It is stored as JSON per app version.
type Manifest struct {
	Manifest    int           `json:"manifest"`
	Kind        string        `json:"kind"` // app | dataset
	Name        string        `json:"name"`
	Slug        string        `json:"slug"`
	Description string        `json:"description,omitempty"`
	Workspace   string        `json:"workspace,omitempty"`
	Category    string        `json:"category,omitempty"`
	Color       string        `json:"color,omitempty"`
	Version     string        `json:"version,omitempty"`
	Toolchain   string        `json:"toolchain"`
	Owners      []string      `json:"owners,omitempty"`
	Connections []string      `json:"connections,omitempty"`
	Tables      []*Table      `json:"tables"`
	Queries     []*Query      `json:"queries"`
	Actions     []*Action     `json:"actions"`
	Exports     []*Export     `json:"exports"`
	Imports     []string      `json:"imports,omitempty"`
	Events      []*EventDef   `json:"events,omitempty"`
	Automations []*Automation `json:"automations,omitempty"`
}

// EventDef declares a custom event an app may emit (e.g. deal.won).
type EventDef struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Visibility  string   `json:"visibility,omitempty"` // private (default) | protected | public
	ShareWith   []string `json:"share_with,omitempty"`
	Payload     []*Arg   `json:"payload,omitempty"` // documented payload fields
}

// Automation is a declarative subscriber: when an event arrives, run an action.
type Automation struct {
	ID      string        `json:"id"`
	On      string        `json:"on"`             // event type, e.g. deal.won or record.inserted
	From    string        `json:"from,omitempty"` // emitting app slug; empty = any app the event is visible to
	Run     AutomationRun `json:"run"`
	Retries *int          `json:"retries,omitempty"`
}

// AutomationRun names the action to call: an own action, or an imported exported action.
type AutomationRun struct {
	App    string         `json:"app,omitempty" yaml:"app"`
	Action string         `json:"action" yaml:"action"`
	Args   map[string]any `json:"args,omitempty" yaml:"args"`
}

// RetryCount returns the configured retries (default 3).
func (a *Automation) RetryCount() int {
	if a.Retries == nil {
		return 3
	}
	return *a.Retries
}

// Emit publishes an event after an action commits.
type Emit struct {
	Event   string         `json:"event" yaml:"event"`
	Payload map[string]any `json:"payload,omitempty" yaml:"payload"`
	// When restricts emission to records whose fields equal these values; on
	// updates at least one of the fields must also have changed.
	When map[string]any `json:"when,omitempty" yaml:"when"`
}

// ActionStep is one step of a composite action, run in the same transaction.
type ActionStep struct {
	Name   string         `json:"name" yaml:"name"`
	Action string         `json:"action,omitempty" yaml:"action"`
	Query  string         `json:"query,omitempty" yaml:"query"`
	Args   map[string]any `json:"args,omitempty" yaml:"args"`
}

// Check is a table-level validation rule compiled to a CHECK constraint.
type Check struct {
	Name    string `json:"name" yaml:"name"`
	Check   string `json:"check" yaml:"check"`
	Message string `json:"message,omitempty" yaml:"message"`
}

type Table struct {
	Name       string     `json:"name"`
	Visibility string     `json:"visibility,omitempty"` // private (default) | protected | public
	ShareWith  []string   `json:"share_with,omitempty"`
	Columns    []*Column  `json:"columns"`
	Indexes    [][]string `json:"indexes,omitempty"`
	RLS        RLS        `json:"rls"`
	Checks     []*Check   `json:"checks,omitempty"`
}

type RLS struct {
	Select string `json:"select,omitempty" yaml:"select"`
	Insert string `json:"insert,omitempty" yaml:"insert"`
	Update string `json:"update,omitempty" yaml:"update"`
	Delete string `json:"delete,omitempty" yaml:"delete"`
}

type Column struct {
	Name      string   `json:"name"`
	Type      string   `json:"type" yaml:"type"`
	Required  bool     `json:"required,omitempty" yaml:"required"`
	Unique    bool     `json:"unique,omitempty" yaml:"unique"`
	Default   any      `json:"default,omitempty" yaml:"default"`
	Values    []string `json:"values,omitempty" yaml:"values"`
	Table     string   `json:"table,omitempty" yaml:"table"`
	OnDelete  string   `json:"on_delete,omitempty" yaml:"on_delete"`
	MaxLength int      `json:"max_length,omitempty" yaml:"max_length"`
	Min       *float64 `json:"min,omitempty" yaml:"min"`
	Max       *float64 `json:"max,omitempty" yaml:"max"`
	MinLength int      `json:"min_length,omitempty" yaml:"min_length"`
	Pattern   string   `json:"pattern,omitempty" yaml:"pattern"`
	// Transitions makes an enum column a state machine: from-state -> allowed next states.
	Transitions map[string][]string `json:"transitions,omitempty" yaml:"transitions"`
	// Initial lists the states a new row may start in (default: any).
	Initial []string `json:"initial,omitempty" yaml:"initial"`
}

type Arg struct {
	Name      string   `json:"name"`
	Type      string   `json:"type,omitempty" yaml:"type"`
	Optional  bool     `json:"optional,omitempty" yaml:"optional"`
	Default   any      `json:"default,omitempty" yaml:"default"`
	Min       *float64 `json:"min,omitempty" yaml:"min"`
	Max       *float64 `json:"max,omitempty" yaml:"max"`
	MaxLength int      `json:"max_length,omitempty" yaml:"max_length"`
	Values    []string `json:"values,omitempty" yaml:"values"`
	Ref       string   `json:"ref,omitempty" yaml:"ref"`
	Source    string   `json:"source,omitempty" yaml:"source"` // "session" for server-injected args
}

type Limits struct {
	MaxRows int    `json:"max_rows,omitempty" yaml:"max_rows"`
	Timeout string `json:"timeout,omitempty" yaml:"timeout"`
}

type Query struct {
	ID          string  `json:"id"`
	Description string  `json:"description,omitempty"`
	SQL         string  `json:"sql"`
	Connection  string  `json:"connection,omitempty"`
	Args        []*Arg  `json:"args"`
	RateLimit   string  `json:"rate_limit"`
	Cache       string  `json:"cache,omitempty"`
	Limits      *Limits `json:"limits,omitempty"`
}

type WebhookRequest struct {
	Method  string            `json:"method" yaml:"method"`
	URL     string            `json:"url" yaml:"url"`
	Headers map[string]string `json:"headers,omitempty" yaml:"headers"`
	Body    any               `json:"body,omitempty" yaml:"body"`
}

type Action struct {
	ID          string          `json:"id"`
	Description string          `json:"description,omitempty"`
	Kind        string          `json:"kind"` // insert_data | merge_data | delete_data | call_webhook | composite
	Table       string          `json:"table,omitempty"`
	Key         []string        `json:"key,omitempty"`
	Upsert      bool            `json:"upsert,omitempty"`
	Args        []*Arg          `json:"args"`
	RateLimit   string          `json:"rate_limit,omitempty"`
	Request     *WebhookRequest `json:"request,omitempty"`
	Steps       []*ActionStep   `json:"steps,omitempty"`
	Emit        []*Emit         `json:"emit,omitempty"`
}

// Visibility levels for tables and exports.
const (
	Private   = "private"   // owning app only
	Protected = "protected" // explicitly granted apps/workspaces (approval required)
	Public    = "public"    // any app in the same workspace, read-only, RLS-scoped
)

// Export is a versioned read contract (kind=view) or write entry point (kind=action)
// that other apps may import. Views live in schema exports_app_{id}.
type Export struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"` // view | action
	Description string    `json:"description,omitempty"`
	Visibility  string    `json:"visibility"`
	ShareWith   []string  `json:"share_with,omitempty"` // app:<slug> | workspace:<slug>
	SQL         string    `json:"sql,omitempty"`
	Columns     []*Column `json:"columns,omitempty"`
	FromTable   bool      `json:"from_table,omitempty"`
}

// ImportRef is a parsed "<app-slug>.<export_id>" import.
type ImportRef struct {
	App    string `json:"app"`
	Export string `json:"export"`
}

func (m *Manifest) Table(name string) *Table {
	for _, t := range m.Tables {
		if t.Name == name {
			return t
		}
	}
	return nil
}

func (t *Table) Column(name string) *Column {
	for _, c := range t.Columns {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// Event finds a declared custom event.
func (m *Manifest) Event(name string) *EventDef {
	for _, e := range m.Events {
		if e.Name == name {
			return e
		}
	}
	return nil
}

func (m *Manifest) Query(id string) *Query {
	for _, q := range m.Queries {
		if q.ID == id {
			return q
		}
	}
	return nil
}

func (m *Manifest) Action(id string) *Action {
	for _, a := range m.Actions {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// AllExports returns declared exports plus tables with protected/public visibility
// (exposed as a view with the table's name and all of its columns).
func (m *Manifest) AllExports() []*Export {
	out := []*Export{}
	for _, t := range m.Tables {
		if t.Visibility == "" || t.Visibility == Private {
			continue
		}
		cols := []*Column{{Name: "id", Type: "uuid"}}
		names := []string{"id"}
		for _, c := range t.Columns {
			typ := c.Type
			if typ == "ref" {
				typ = "uuid"
			}
			cols = append(cols, &Column{Name: c.Name, Type: typ})
			names = append(names, QuoteIdent(c.Name))
		}
		cols = append(cols, &Column{Name: "created_at", Type: "timestamp"}, &Column{Name: "created_by", Type: "uuid"}, &Column{Name: "updated_at", Type: "timestamp"})
		names = append(names, "created_at", "created_by", "updated_at")
		out = append(out, &Export{Name: t.Name, Kind: "view", Visibility: t.Visibility, ShareWith: t.ShareWith,
			SQL: "select " + strings.Join(names, ", ") + " from " + QuoteIdent(t.Name), Columns: cols, FromTable: true})
	}
	return append(out, m.Exports...)
}

// Export finds an export (declared or table-derived) by name.
func (m *Manifest) Export(name string) *Export {
	for _, e := range m.AllExports() {
		if e.Name == name {
			return e
		}
	}
	return nil
}

// ParsedImports returns the imports split into app slug and export id.
func (m *Manifest) ParsedImports() []ImportRef {
	out := []ImportRef{}
	for _, s := range m.Imports {
		if r, ok := ParseImport(s); ok {
			out = append(out, r)
		}
	}
	return out
}
