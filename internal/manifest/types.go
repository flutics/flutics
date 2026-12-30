// Package manifest parses, validates and plans Flutics app manifests (flutics.yaml).
// The same package is used by the API server, the CLI and the MCP server so that
// validation results are identical everywhere.
package manifest

import "strings"

// Manifest is the normalized form of flutics.yaml. It is stored as JSON per app version.
type Manifest struct {
	Manifest    int                       `json:"manifest"`
	Kind        string                    `json:"kind"` // app | dataset
	Name        string                    `json:"name"`
	Slug        string                    `json:"slug"`
	Description string                    `json:"description,omitempty"`
	Labels      map[string]LocalizedLabel `json:"labels,omitempty" yaml:"labels,omitempty"`
	Workspace   string                    `json:"workspace,omitempty"`
	Category    string                    `json:"category,omitempty"`
	Color       string                    `json:"color,omitempty"`
	Version     string                    `json:"version,omitempty"`
	Toolchain   string                    `json:"toolchain"`
	// Agent is the app-wide default for agent exposure: read (queries only),
	// all (queries and actions) or none. Empty means read.
	Agent          string            `json:"agent,omitempty" yaml:"agent"`
	Owners         []string          `json:"owners,omitempty"`
	Connections    []*Connection     `json:"connections,omitempty"`
	Secrets        []*SecretRef      `json:"secrets,omitempty" yaml:"secrets"`
	Groups         []GroupDecl       `json:"groups,omitempty" yaml:"groups"`
	Sequences      []Sequence        `json:"sequences,omitempty" yaml:"sequences"`
	StateMachines  []StateMachine    `json:"state_machines,omitempty"`
	Tables         []*Table          `json:"tables"`
	Queries        []*Query          `json:"queries"`
	Actions        []*Action         `json:"actions"`
	Exports        []*Export         `json:"exports"`
	Semantic       *Semantic         `json:"semantic,omitempty" yaml:"semantic"`
	Imports        []string          `json:"imports,omitempty"`
	Subscribes     []*Subscription   `json:"subscribes,omitempty" yaml:"subscribes"`
	Schedules      []*Schedule       `json:"schedules,omitempty" yaml:"schedules"`
	Links          map[string]string `json:"links,omitempty" yaml:"links"`
	Search         *Search           `json:"search,omitempty" yaml:"search"`
	Cache          []*CacheNamespace `json:"cache,omitempty" yaml:"cache"`
	Realtime       []*Channel        `json:"realtime,omitempty" yaml:"realtime"`
	Uploads        *Uploads          `json:"uploads,omitempty" yaml:"uploads"`
	EmailTemplates []*EmailTemplate  `json:"email_templates,omitempty" yaml:"email_templates"`
	Integrations   []*Integration    `json:"integrations,omitempty" yaml:"integrations"`
	Access         Access            `json:"access,omitempty"`
	Permissions    []string          `json:"permissions,omitempty" yaml:"permissions"`
}

// LocalizedLabel is a manifest's display name and description for one locale.
type LocalizedLabel struct {
	Name        string `json:"name,omitempty" yaml:"name,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// Access declares whether an app may be shared with external users or opened anonymously.
type Access struct {
	External  bool   `json:"external,omitempty" yaml:"external"`
	Public    bool   `json:"public,omitempty" yaml:"public"`
	LinkCheck string `json:"link_check,omitempty" yaml:"link_check"` // query id; must return a row for a valid capability link
}

// Connection declares an external data source the app's queries may use. The
// workspace admin registers a connection with the same name (Settings >
// Connections); publishing fails when it is missing. Flutics Postgres is the
// default and is never declared.
type Connection struct {
	Name string `json:"name" yaml:"name"`
	Kind string `json:"kind" yaml:"kind"` // snowflake
}

// SecretRef declares a workspace or shared instance secret an app may use.
type SecretRef struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description"`
	// Optional lets the app publish while the secret is not in the vault yet.
	// What needs it (an optional webhook, a signed hook) stays dormant until it is set.
	Optional bool `json:"optional,omitempty" yaml:"optional"`
}

// ConnectionKinds are the supported external connection kinds.
var ConnectionKinds = []string{"snowflake"}

// Integration declares a provider whose events this app handles. The action
// must be a hook action; the cell runs it only for verified broker events.
type Integration struct {
	Provider string `json:"provider" yaml:"provider"`
	Action   string `json:"action" yaml:"action"`
}

// IntegrationProviders are the providers an app may declare.
var IntegrationProviders = []string{"meta"}

// PermissionIntegrationsSend lets an app send through the connections broker.
const PermissionIntegrationsSend = "integrations:send"

type Table struct {
	Name           string     `json:"name"`
	RenameFrom     string     `json:"rename_from,omitempty" yaml:"rename_from"`
	Migrate        []string   `json:"migrate,omitempty" yaml:"migrate"`
	PostMigrate    []string   `json:"post_migrate,omitempty" yaml:"post_migrate"`
	Hooks          []string   `json:"hooks,omitempty" yaml:"hooks"` // idempotent SQL run on every publish (functions, triggers)
	Visibility     string     `json:"visibility,omitempty"`         // private (default) | protected | public
	ShareWith      []string   `json:"share_with,omitempty"`
	Columns        []*Column  `json:"columns"`
	Indexes        [][]string `json:"indexes,omitempty"`
	RLS            RLS        `json:"rls"`
	AllowExternal  bool       `json:"allow_external,omitempty" yaml:"allow_external"`
	AllowAnonymous bool       `json:"allow_anonymous,omitempty" yaml:"allow_anonymous"`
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
}

type Arg struct {
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty" yaml:"description"`
	Type             string   `json:"type,omitempty" yaml:"type"`
	Required         bool     `json:"required,omitempty" yaml:"required"`
	Optional         bool     `json:"optional,omitempty" yaml:"optional"`
	Default          any      `json:"default,omitempty" yaml:"default"`
	Min              *float64 `json:"min,omitempty" yaml:"min"`
	Max              *float64 `json:"max,omitempty" yaml:"max"`
	MaxLength        int      `json:"max_length,omitempty" yaml:"max_length"`
	Values           []string `json:"values,omitempty" yaml:"values"`
	Ref              string   `json:"ref,omitempty" yaml:"ref"`
	Source           string   `json:"source,omitempty" yaml:"source"` // "session" for server-injected args
	MimeTypes        []string `json:"mime_types,omitempty" yaml:"mime_types"`
	Extensions       []string `json:"extensions,omitempty" yaml:"extensions"`
	MaxBytes         int      `json:"max_bytes,omitempty" yaml:"max_bytes"`
	MaxFilesPerActor int      `json:"max_files_per_actor,omitempty" yaml:"max_files_per_actor"`
	Retention        string   `json:"retention,omitempty" yaml:"retention"`
	AllowInternal    bool     `json:"allow_internal,omitempty" yaml:"allow_internal"`
	AllowExternal    bool     `json:"allow_external,omitempty" yaml:"allow_external"`
	AllowAnonymous   bool     `json:"allow_anonymous,omitempty" yaml:"allow_anonymous"`
	RequireLinkToken bool     `json:"require_link_token,omitempty" yaml:"require_link_token"`
}

type Limits struct {
	MaxRows  int    `json:"max_rows,omitempty" yaml:"max_rows"`
	MaxBytes int    `json:"max_bytes,omitempty" yaml:"max_bytes"`
	Timeout  string `json:"timeout,omitempty" yaml:"timeout"`
}

// ActionLimits is optional per-action statement_timeout (insert/merge/delete/transaction).
type ActionLimits struct {
	Timeout string `json:"timeout,omitempty" yaml:"timeout"`
}

type Query struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	// Agent overrides the app default for this query (nil follows it).
	Agent *bool  `json:"agent,omitempty" yaml:"agent"`
	SQL   string `json:"sql"`
	// Aggregate declares a report instead of hand-written sql (compiled at validation).
	Aggregate  *Aggregate `json:"aggregate,omitempty" yaml:"aggregate"`
	Connection string     `json:"connection,omitempty"` // empty = Flutics Postgres
	// Snowflake session settings (only with a Snowflake connection). The
	// connection's OAuth scope is session:role-any, so the query picks the role
	// and Snowflake checks that the signed-in user holds it.
	Role           string  `json:"role,omitempty"`
	Warehouse      string  `json:"warehouse,omitempty"`
	Database       string  `json:"database,omitempty"`
	Schema         string  `json:"schema,omitempty"`
	Args           []*Arg  `json:"args"`
	RateLimit      string  `json:"rate_limit"`
	Limits         *Limits `json:"limits,omitempty"`
	AllowExternal  bool    `json:"allow_external,omitempty" yaml:"allow_external"`
	AllowAnonymous bool    `json:"allow_anonymous,omitempty" yaml:"allow_anonymous"`
	Require        string  `json:"require,omitempty" yaml:"require"`
}

type WebhookRequest struct {
	Method string `json:"method" yaml:"method"`
	// URL is an http(s) URL. {{args.name}}, {{user.id}}, {{user.email}},
	// {{user.name}} and {{app.slug}} are substituted and URL-escaped per path
	// segment (slashes separate segments; "." and ".." are rejected).
	// {{secret:name}} resolves from the app's workspace vault secret and is
	// rejected at publish time when the manifest does not declare name.
	URL     string            `json:"url" yaml:"url"`
	Headers map[string]string `json:"headers,omitempty" yaml:"headers"`
	Body    any               `json:"body,omitempty" yaml:"body"`
	// Sign names the secret used to HMAC-sign the request (Flutics-Signature
	// header). For a sync call the declared vault secret is used when the
	// manifest declares Sign under secrets:, else FLUTICS_SECRET_<NAME>. Without
	// Sign the server-wide FLUTICS_WEBHOOK_SIGNING_SECRET is used when set.
	Sign string `json:"sign,omitempty" yaml:"sign"`
	// Optional (after_commit webhooks only) skips the step instead of failing
	// delivery when a {{secret:name}} it references is not configured, so an
	// app can ship an integration that stays dormant until the secret is set.
	Optional bool `json:"optional,omitempty" yaml:"optional"`
}

// ActionHook makes an action callable only by a signed inbound webhook.
type ActionHook struct {
	// Secret names a declared secret; the request must carry a valid
	// Flutics-Signature over its raw body made with it.
	Secret string `json:"secret" yaml:"secret"`
}

type Action struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	// Agent overrides the app default for this action (nil follows it).
	Agent *bool `json:"agent,omitempty" yaml:"agent"`
	// AgentConfirm asks the server to require explicit confirmation before an
	// agent runs this action (agent: {confirm: true} in the manifest).
	AgentConfirm   bool               `json:"agent_confirm,omitempty" yaml:"agent_confirm"`
	Kind           string             `json:"kind"`                 // insert_data | merge_data | delete_data | call_webhook | transaction
	Connection     string             `json:"connection,omitempty"` // always rejected: connections are read-only
	Table          string             `json:"table,omitempty"`
	Key            []string           `json:"key,omitempty"`
	Upsert         bool               `json:"upsert,omitempty"`
	Args           []*Arg             `json:"args"`
	RateLimit      string             `json:"rate_limit,omitempty"`
	Limits         *ActionLimits      `json:"limits,omitempty" yaml:"limits"`
	AllowExternal  bool               `json:"allow_external,omitempty" yaml:"allow_external"`
	AllowAnonymous bool               `json:"allow_anonymous,omitempty" yaml:"allow_anonymous"`
	AllowShared    bool               `json:"allow_shared,omitempty" yaml:"allow_shared"`
	Request        *WebhookRequest    `json:"request,omitempty"`
	Require        string             `json:"require,omitempty" yaml:"require"` // workspace group slug
	Assertions     []*Assertion       `json:"assertions,omitempty" yaml:"assertions"`
	Mutations      []*Mutation        `json:"mutations,omitempty" yaml:"mutations"`
	Audit          *ActionAudit       `json:"audit,omitempty" yaml:"audit"`
	AfterCommit    []*AfterCommitStep `json:"after_commit,omitempty" yaml:"after_commit"`
	Emits          []*Emit            `json:"emits,omitempty" yaml:"emits"`
	Publishes      []*Publish         `json:"publishes,omitempty" yaml:"publishes"`
	Caches         []*CacheWrite      `json:"caches,omitempty" yaml:"caches"`
	// Queue lets the app enqueue this action to run later as the enqueuing user.
	Queue bool `json:"queue,omitempty" yaml:"queue"`
	// Hook, when set, makes this a hook-only action: it runs for a signed POST
	// to .../hooks/{id} and for nobody else.
	Hook *ActionHook `json:"hook,omitempty" yaml:"hook"`
}

// AfterCommitStep runs after the transaction commits (via the outbox worker).
type AfterCommitStep struct {
	Webhook *WebhookRequest `json:"webhook,omitempty" yaml:"webhook"`
	Email   *EmailStep      `json:"email,omitempty" yaml:"email"`
}

// EmailStep sends transactional email after commit.
type EmailStep struct {
	To             []string          `json:"to,omitempty" yaml:"to"`
	Cc             []string          `json:"cc,omitempty" yaml:"cc"`
	Bcc            []string          `json:"bcc,omitempty" yaml:"bcc"`
	ToQuery        string            `json:"to_query,omitempty" yaml:"to_query"`
	PerRow         bool              `json:"per_row,omitempty" yaml:"per_row"`
	From           string            `json:"from,omitempty" yaml:"from"`
	ReplyTo        string            `json:"reply_to,omitempty" yaml:"reply_to"`
	Subject        string            `json:"subject,omitempty" yaml:"subject"`
	Text           string            `json:"text,omitempty" yaml:"text"`
	HTML           string            `json:"html,omitempty" yaml:"html"`
	Template       string            `json:"template,omitempty" yaml:"template"`
	Attachments    []EmailAttachment `json:"attachments,omitempty" yaml:"attachments"`
	IdempotencyKey string            `json:"idempotency_key,omitempty" yaml:"idempotency_key"`
}

type EmailAttachment struct {
	File     string `json:"file" yaml:"file"`
	Filename string `json:"filename,omitempty" yaml:"filename"`
}

// EmailTemplate is a reusable message layout.
type EmailTemplate struct {
	ID      string `json:"id" yaml:"id"`
	Subject string `json:"subject,omitempty" yaml:"subject"`
	Text    string `json:"text,omitempty" yaml:"text"`
	HTML    string `json:"html,omitempty" yaml:"html"`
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

// Conn finds a declared connection by name.
func (m *Manifest) Conn(name string) *Connection {
	for _, c := range m.Connections {
		if c.Name == name {
			return c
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

// Integration returns the declared integration for a provider, or nil.
func (m *Manifest) Integration(provider string) *Integration {
	for _, in := range m.Integrations {
		if in.Provider == provider {
			return in
		}
	}
	return nil
}

// HasPermission reports whether the app declares a browser permission.
func (m *Manifest) HasPermission(p string) bool {
	for _, x := range m.Permissions {
		if x == p {
			return true
		}
	}
	return false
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
		// Deliberately no updated_by/deleted_* in the contract: these views are a
		// versioned contract, and a new column forces every importing app onto a
		// new export version. Archived rows are filtered out instead.
		out = append(out, &Export{Name: t.Name, Kind: "view", Visibility: t.Visibility, ShareWith: t.ShareWith,
			SQL: "select " + strings.Join(names, ", ") + " from " + QuoteIdent(t.Name) + " where deleted_at is null", Columns: cols, FromTable: true})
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

// Agent exposure modes for the app-level agent: field.
const (
	AgentRead = "read" // queries only (same as unset)
	AgentAll  = "all"  // queries and actions
	AgentNone = "none" // no agent access at all
)

// AgentMode returns the app-level agent mode, defaulting to read.
func (m *Manifest) AgentMode() string {
	if m.Agent == "" {
		return AgentRead
	}
	return m.Agent
}

// QueryExposed reports whether a query may be turned into an agent tool.
// A per-query agent: true|false overrides the app default; agent: none hides
// everything.
func (m *Manifest) QueryExposed(q *Query) bool {
	if m.AgentMode() == AgentNone {
		return false
	}
	if q.Agent != nil {
		return *q.Agent
	}
	return true
}

// ActionExposed reports whether an action may be turned into an agent tool.
// Actions of every kind are denied unless the app says agent: all or the action
// says agent: true; agent: false always hides one. agent: none hides everything.
func (m *Manifest) ActionExposed(a *Action) bool {
	if m.AgentMode() == AgentNone {
		return false
	}
	if a.Agent != nil {
		return *a.Agent
	}
	return m.AgentMode() == AgentAll
}
