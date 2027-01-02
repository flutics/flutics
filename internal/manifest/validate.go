package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Issue is a single validation finding. Path points at the manifest element.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (i Issue) String() string { return i.Path + ": " + i.Message }

// Result of validating a manifest.
type Result struct {
	Errors   []Issue   `json:"errors"`
	Warnings []Issue   `json:"warnings"`
	Compiled *Compiled `json:"-"`
}

func (r *Result) OK() bool { return len(r.Errors) == 0 }

func (r *Result) err(path, f string, a ...any) {
	r.Errors = append(r.Errors, Issue{path, fmt.Sprintf(f, a...)})
}

const (
	maxManifestResultBytes   = 10 << 20
	maxManifestQueryTimeout  = 30 * time.Second
	maxManifestActionTimeout = 30 * time.Second
)

func validateQueryLimits(r *Result, p string, lim *Limits) {
	if lim.MaxRows != 0 && (lim.MaxRows < 1 || lim.MaxRows > 10000) {
		r.err(p+".max_rows", "must be from 1 to 10000, or omit for the server default")
	}
	if lim.MaxBytes != 0 && (lim.MaxBytes < 1 || lim.MaxBytes > maxManifestResultBytes) {
		r.err(p+".max_bytes", "must be from 1 to %d bytes, or omit for the server default", maxManifestResultBytes)
	}
	if lim.Timeout != "" {
		if d, err := time.ParseDuration(lim.Timeout); err != nil || d <= 0 {
			r.err(p+".timeout", "must be a positive duration")
		} else if d > maxManifestQueryTimeout {
			r.err(p+".timeout", "must not exceed %s (default FLUTICS_MAX_QUERY_TIMEOUT)", maxManifestQueryTimeout)
		}
	}
}

func validateActionLimits(r *Result, p string, lim *ActionLimits) {
	if lim.Timeout != "" {
		if d, err := time.ParseDuration(lim.Timeout); err != nil || d <= 0 {
			r.err(p+".timeout", "must be a positive duration")
		} else if d > maxManifestActionTimeout {
			r.err(p+".timeout", "must not exceed %s (default FLUTICS_MAX_ACTION_TIMEOUT)", maxManifestActionTimeout)
		}
	}
}
func (r *Result) warn(path, f string, a ...any) {
	r.Warnings = append(r.Warnings, Issue{path, fmt.Sprintf(f, a...)})
}

// Error joins all errors into a single message.
func (r *Result) Error() string {
	parts := []string{}
	for _, e := range r.Errors {
		parts = append(parts, e.String())
	}
	return strings.Join(parts, "; ")
}

// CompiledQuery is a validated, parameterized query ready to execute.
type CompiledQuery struct {
	Query  *Query
	SQL    string
	Params []string
	Args   map[string]*Arg
}

// Compiled holds executable artifacts produced by validation.
type Compiled struct {
	Queries       map[string]*CompiledQuery
	Views         map[string]string
	Transactions  map[string]*CompiledTransaction
	Emits         map[string][]*CompiledEmit // by action id
	StateMachines map[string]*CompiledStateMachine
	Caches        map[string][]*CompiledCacheWrite // by action id
	Publishes     map[string][]*CompiledPublish    // by action id
	Authorize     map[string]*CompiledAuthorize    // by channel name
}

var (
	identRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	slugRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]$`)
	// Group slugs come from the group name (core.Slugify), so "hr" and "3d-team" are valid.
	groupSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	semverRe    = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	exportRe    = regexp.MustCompile(`^[a-z][a-z0-9_]*_v[0-9]+$`)
	colorRe     = regexp.MustCompile(`^(#[0-9a-fA-F]{6}|[a-z]+)$`)
)

// SupportedToolchains are the toolchain versions served by the content origin.
var SupportedToolchains = []string{"2026.10"}

// PlatformColumns are added to every table by Flutics.
var PlatformColumns = []string{"id", "created_at", "created_by", "updated_at", "updated_by", "deleted_at", "deleted_by"}

// ReservedArgs are injected server-side from the caller's session.
var ReservedArgs = map[string]string{"user_id": "user", "user_email": "text"}

var reservedTables = map[string]bool{
	"flutics_users":         true,
	"flutics_groups":        true,
	"flutics_group_members": true,
	"users":                 false,
}

func isPlatformCol(n string) bool {
	for _, p := range PlatformColumns {
		if p == n {
			return true
		}
	}
	return false
}

var alterTableRe = regexp.MustCompile(`(?i)\balter\s+table\b`)

// allowColumns adds the real columns to a set of allowed relations, keyed
// "table.column", and "table.*" where no column can be missing from them.
func allowColumns(m *Manifest, allowed map[string]bool) {
	altered := false // a hook may add columns to any table of the app
	for _, t := range m.Tables {
		for _, stmts := range [][]string{t.Hooks, t.Migrate, t.PostMigrate} {
			altered = altered || alterTableRe.MatchString(strings.Join(stmts, "\n"))
		}
	}
	for _, t := range m.Tables {
		allowed[t.Name+".*"] = !altered
		for _, c := range t.Columns {
			allowed[t.Name+"."+c.Name] = true
		}
		for _, c := range append([]string{"tableoid", "ctid", "xmin", "xmax", "cmin", "cmax"}, PlatformColumns...) {
			allowed[t.Name+"."+c] = true
		}
	}
	for view, cols := range map[string]string{
		"flutics_users": "* id name email", "flutics_groups": "* id name slug description", "flutics_group_members": "* group_id user_id email name",
	} {
		for _, c := range strings.Fields(cols) {
			allowed[view+"."+c] = true
		}
	}
}

// Validate checks a manifest, normalizes defaults (argument types inherited from
// columns, default rate limits) and compiles queries. It never touches a database.
func Validate(m *Manifest) *Result { return validate(m, false) }

// ValidateStored is Validate for the manifest of an installed app: SQL functions
// that are no longer accepted at publish keep working until its next publish.
func ValidateStored(m *Manifest) *Result { return validate(m, true) }

func validate(m *Manifest, stored bool) *Result {
	r := &Result{Errors: []Issue{}, Warnings: []Issue{}}
	if m.Manifest != 1 {
		r.err("manifest", "must be 1")
	}
	if m.Kind != "app" && m.Kind != "dataset" {
		r.err("kind", "must be app or dataset")
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 80 {
		r.err("name", "is required (max 80 characters)")
	}
	if !slugRe.MatchString(m.Slug) {
		r.err("slug", "must be 3-50 lowercase letters, digits or dashes, starting with a letter")
	}
	if len(m.Description) > 500 {
		r.err("description", "max 500 characters")
	}
	for loc, l := range m.Labels {
		if loc != "en" && loc != "pt-BR" {
			r.err("labels."+loc, "unsupported locale %q (supported: en, pt-BR)", loc)
		}
		if l.Name == "" && l.Description == "" {
			r.err("labels."+loc, "needs name or description")
		}
		if len(l.Name) > 80 {
			r.err("labels."+loc+".name", "max 80 characters")
		}
		if len(l.Description) > 500 {
			r.err("labels."+loc+".description", "max 500 characters")
		}
	}
	if m.Toolchain == "" {
		m.Toolchain = SupportedToolchains[len(SupportedToolchains)-1]
	}
	if !contains(SupportedToolchains, m.Toolchain) {
		r.err("toolchain", "unsupported toolchain %q (supported: %s)", m.Toolchain, strings.Join(SupportedToolchains, ", "))
	}
	switch m.Agent {
	case "", AgentRead, AgentAll, AgentNone:
	default:
		r.err("agent", "must be read, all or none")
	}
	if m.Version != "" && !semverRe.MatchString(m.Version) {
		r.err("version", "must be semver like 1.2.0")
	}
	if m.Color != "" && !colorRe.MatchString(m.Color) {
		r.err("color", "must be a color name or #rrggbb")
	}
	for i, o := range m.Owners {
		if !strings.HasPrefix(o, "group:") && !strings.HasPrefix(o, "user:") {
			r.err(fmt.Sprintf("owners[%d]", i), "must be group:<slug> or user:<email>")
		}
	}
	for i, perm := range m.Permissions {
		if perm != "microphone" && perm != PermissionIntegrationsSend {
			r.err(fmt.Sprintf("permissions[%d]", i), "unknown permission %q (supported: microphone, %s)", perm, PermissionIntegrationsSend)
		}
	}
	for _, iss := range ValidateDeclaredGroups("groups", m.Groups) {
		r.Errors = append(r.Errors, iss)
	}
	conns := map[string]*Connection{}
	for i, c := range m.Connections {
		p := fmt.Sprintf("connections[%d]", i)
		if !identRe.MatchString(c.Name) {
			r.err(p+".name", "connection names must be lowercase identifiers")
		}
		if conns[c.Name] != nil {
			r.err(p, "duplicate connection %q", c.Name)
		}
		if !contains(ConnectionKinds, c.Kind) {
			r.err(p+".kind", "must be snowflake (Flutics Postgres is the default; omit connection on the query)")
		}
		conns[c.Name] = c
	}

	tables := map[string]*Table{}
	for _, t := range m.Tables {
		p := "tables." + t.Name
		if !identRe.MatchString(t.Name) {
			r.err(p, "table names must be lowercase identifiers")
		}
		if strings.HasPrefix(t.Name, "pg_") || strings.HasPrefix(t.Name, "flutics") {
			r.err(p, "table name is reserved")
		}
		if tables[t.Name] != nil {
			r.err(p, "duplicate table")
		}
		tables[t.Name] = t
	}
	allowed := map[string]bool{
		"flutics_users":         true,
		"flutics_groups":        true,
		"flutics_group_members": true,
	}
	for n := range tables {
		allowed[n] = true
	}
	allowOwnFuncs(m, allowed)
	allowColumns(m, allowed)
	if stored {
		allowed[anyFunc] = true
	}
	viewAllowed := map[string]bool{}
	for k, v := range allowed {
		viewAllowed[k] = v
	}
	importNames := map[string]bool{}
	seenImports := map[string]bool{}
	for i, s := range m.Imports {
		p := fmt.Sprintf("imports[%d]", i)
		ref, ok := ParseImport(s)
		if !ok {
			r.err(p, "must be <app-slug>.<export_id>, e.g. crm.deals_v1")
			continue
		}
		if ref.App == m.Slug {
			r.err(p, "an app cannot import from itself")
		}
		if seenImports[s] {
			r.err(p, "duplicate import")
		}
		seenImports[s] = true
		if tables[ref.Export] != nil {
			r.err(p, "import %q collides with table %q", s, ref.Export)
		}
		if importNames[ref.Export] {
			r.err(p, "two imports share the name %q", ref.Export)
		}
		importNames[ref.Export] = true
		allowed[ref.Export] = true
	}

	for _, t := range m.Tables {
		p := "tables." + t.Name
		if len(t.Columns) == 0 {
			r.err(p+".columns", "at least one column is required")
		}
		cols := map[string]bool{}
		for _, c := range t.Columns {
			cp := p + ".columns." + c.Name
			if !identRe.MatchString(c.Name) {
				r.err(cp, "column names must be lowercase identifiers")
			}
			if isPlatformCol(c.Name) {
				r.err(cp, "%q is added by Flutics automatically", c.Name)
			}
			if cols[c.Name] {
				r.err(cp, "duplicate column")
			}
			cols[c.Name] = true
			validateColumn(r, cp, c, tables)
		}
		for i, idx := range t.Indexes {
			if len(idx) == 0 {
				r.err(fmt.Sprintf("%s.indexes[%d]", p, i), "empty index")
			}
			for _, c := range idx {
				if !cols[c] && !isPlatformCol(c) {
					r.err(fmt.Sprintf("%s.indexes[%d]", p, i), "unknown column %q", c)
				}
			}
		}
		if t.RLS == (RLS{}) {
			r.warn(p+".rls", "no RLS policies: every row is hidden and writes are denied")
		}
		for op, expr := range map[string]string{"select": t.RLS.Select, "insert": t.RLS.Insert, "update": t.RLS.Update, "delete": t.RLS.Delete} {
			if expr == "" {
				continue
			}
			if err := CheckExpr(expr, t.Name, viewAllowed); err != nil {
				r.err(p+".rls."+op, "%v", err)
			}
		}
	}

	comp := &Compiled{Queries: map[string]*CompiledQuery{}, Views: map[string]string{}, Transactions: map[string]*CompiledTransaction{}, Emits: map[string][]*CompiledEmit{}, StateMachines: map[string]*CompiledStateMachine{}, Caches: map[string][]*CompiledCacheWrite{}, Publishes: map[string][]*CompiledPublish{}, Authorize: map[string]*CompiledAuthorize{}}
	validateLive(r, m, allowed, comp)
	validateSemantic(r, m)
	qids := map[string]bool{}
	for i, q := range m.Queries {
		p := fmt.Sprintf("queries[%d]", i)
		if q.ID != "" {
			p = "queries." + q.ID
		}
		if !identRe.MatchString(q.ID) {
			r.err(p+".id", "query ids must be lowercase identifiers")
		}
		if qids[q.ID] {
			r.err(p, "duplicate query id")
		}
		qids[q.ID] = true
		if q.Require != "" && !groupSlugRe.MatchString(q.Require) {
			r.err(p+".require", "must be a workspace group slug like finance-approvers")
		}
		external := q.Connection != ""
		if external && conns[q.Connection] == nil {
			r.err(p+".connection", "connection %q is not declared in connections", q.Connection)
		}
		for _, f := range []struct{ name, val string }{{"role", q.Role}, {"warehouse", q.Warehouse}, {"database", q.Database}, {"schema", q.Schema}} {
			if f.val == "" {
				continue
			}
			if !external {
				r.err(p+"."+f.name, "only valid on queries with a Snowflake connection")
			} else if !ValidSnowflakeIdent(f.val) {
				r.err(p+"."+f.name, "must be an unquoted Snowflake identifier")
			}
		}
		if q.RateLimit == "" {
			q.RateLimit = "120/min"
			r.warn(p+".rate_limit", "missing; defaulting to 120/min")
		} else if _, _, err := ParseRate(q.RateLimit); err != nil {
			r.err(p+".rate_limit", "%v", err)
		}
		if q.Limits != nil {
			validateQueryLimits(r, p+".limits", q.Limits)
		}
		args := map[string]*Arg{}
		for _, a := range q.Args {
			validateArg(r, p+".args."+a.Name, a, m)
			args[a.Name] = a
		}
		if q.Aggregate != nil {
			sql, ok := compileAggregate(r, p, m, q)
			if !ok {
				continue
			}
			q.SQL = sql
		}
		if strings.TrimSpace(q.SQL) == "" {
			r.err(p+".sql", "is required")
			continue
		}
		var rw Rewritten
		var err error
		if external {
			rw, err = RewriteSnowflakePlaceholders(q.SQL)
		} else {
			rw, err = RewritePlaceholders(q.SQL, func(n string) string {
				if a := args[n]; a != nil {
					return argPGType(a.Type)
				}
				if t, ok := ReservedArgs[n]; ok {
					return argPGType(t)
				}
				return ""
			})
		}
		if err != nil {
			r.err(p+".sql", "%v", err)
			continue
		}
		used := map[string]bool{}
		for _, n := range rw.Names {
			used[n] = true
			if args[n] == nil {
				if t, ok := ReservedArgs[n]; ok {
					a := &Arg{Name: n, Type: t, Source: "session"}
					args[n] = a
					q.Args = append(q.Args, a)
				} else {
					r.err(p+".sql", "placeholder :%s is not declared in args", n)
				}
			}
		}
		for _, a := range q.Args {
			if !used[a.Name] {
				r.warn(p+".args."+a.Name, "declared but not used in sql")
			}
		}
		if external {
			err = CheckSnowflakeSelect(q.SQL)
		} else {
			err = CheckSelect(rw.SQL, allowed)
		}
		if err != nil {
			r.err(p+".sql", "%v", err)
			continue
		}
		comp.Queries[q.ID] = &CompiledQuery{Query: q, SQL: rw.SQL, Params: rw.Names, Args: args}
	}
	if m.Access.LinkCheck != "" {
		if cq := comp.Queries[m.Access.LinkCheck]; cq == nil {
			r.err("access.link_check", "unknown query %q", m.Access.LinkCheck)
		} else if !cq.Query.AllowAnonymous {
			r.err("access.link_check", "query %q must set allow_anonymous: true", m.Access.LinkCheck)
		} else if cq.Query.Require != "" {
			r.err("access.link_check", "query %q cannot use require: link checks run without a signed-in user", m.Access.LinkCheck)
		}
	}

	for i := range m.StateMachines {
		validateStateMachine(r, m, tables, &m.StateMachines[i], comp)
	}

	seqNames := map[string]bool{}
	for i, seq := range m.Sequences {
		p := fmt.Sprintf("sequences[%d]", i)
		if seq.Name != "" {
			p = "sequences." + seq.Name
		}
		if !identRe.MatchString(seq.Name) {
			r.err(p+".name", "sequence names must be lowercase identifiers")
		}
		if seqNames[seq.Name] {
			r.err(p, "duplicate sequence %q", seq.Name)
		}
		seqNames[seq.Name] = true
		if strings.TrimSpace(seq.Mask) == "" {
			r.err(p+".mask", "is required (e.g. FA{yy}{mm}-{0000})")
		}
	}

	aids := map[string]bool{}
	for i, a := range m.Actions {
		p := fmt.Sprintf("actions[%d]", i)
		if a.ID != "" {
			p = "actions." + a.ID
		}
		if !identRe.MatchString(a.ID) {
			r.err(p+".id", "action ids must be lowercase identifiers")
		}
		if aids[a.ID] {
			r.err(p, "duplicate action id")
		}
		aids[a.ID] = true
		if a.RateLimit == "" {
			a.RateLimit = "60/min"
			r.warn(p+".rate_limit", "missing; defaulting to 60/min")
		} else if _, _, err := ParseRate(a.RateLimit); err != nil {
			r.err(p+".rate_limit", "%v", err)
		}
		if a.Connection != "" {
			if conns[a.Connection] != nil {
				r.err(p+".connection", "%s connections are read-only; actions can only change this app's tables", conns[a.Connection].Kind)
			} else {
				r.err(p+".connection", "connection %q is not declared in connections; actions can only change this app's tables", a.Connection)
			}
		}
		if a.Limits != nil {
			validateActionLimits(r, p+".limits", a.Limits)
		}
		// Unchecked before require: applied to these kinds, so installed apps are left alone.
		if !stored && a.Kind != "transaction" && a.Require != "" && !groupSlugRe.MatchString(a.Require) {
			r.err(p+".require", "must be a workspace group slug like finance-approvers")
		}
		validateAction(r, p, a, m, tables, seqNames, allowed, comp)
		if a.Queue && slices.ContainsFunc(a.Args, func(ar *Arg) bool { return ar.Type == "file" }) {
			r.err(p+".queue", "queued actions cannot take file arguments")
		}
		if a.Kind != "transaction" { // transactions compile emits with their step variables
			validateEmits(r, p, a, m, nil, allowed, comp)
			validatePublishes(r, p, a, m, nil, allowed, comp)
			validateCaches(r, p, a, m, nil, allowed, comp)
		}
	}
	seenIntegrations := map[string]bool{}
	for i, in := range m.Integrations {
		p := fmt.Sprintf("integrations[%d]", i)
		if !contains(IntegrationProviders, in.Provider) {
			r.err(p+".provider", "must be meta")
		}
		if seenIntegrations[in.Provider] {
			r.err(p+".provider", "duplicate integration %q", in.Provider)
		}
		seenIntegrations[in.Provider] = true
		if a := m.Action(in.Action); a == nil {
			r.err(p+".action", "action %q is not declared", in.Action)
		} else if a.Hook == nil {
			r.err(p+".action", "must be a hook action")
		}
	}
	validateUploads(r, m)
	validateAgentMetadata(r, m)
	validateSubscriptions(r, m)
	validateEmitSchemas(r, m)
	validateSchedules(r, m)
	validateLinksSearch(r, m)

	exportNames := map[string]bool{}
	for _, t := range m.Tables {
		validateVisibility(r, "tables."+t.Name, t.Visibility, t.ShareWith, true)
		if t.Visibility != "" && t.Visibility != Private {
			exportNames[t.Name] = true
		}
	}
	for i, e := range m.Exports {
		p := fmt.Sprintf("exports[%d]", i)
		if e.Name != "" {
			p = "exports." + e.Name
		}
		validateVisibility(r, p, e.Visibility, e.ShareWith, false)
		if exportNames[e.Name] {
			r.err(p, "duplicate export name")
		}
		exportNames[e.Name] = true
		switch e.Kind {
		case "action":
			if a := m.Action(e.Name); a == nil {
				r.err(p+".name", "exported actions must name an action of this app")
			}
			if e.SQL != "" || len(e.Columns) > 0 {
				r.err(p, "action exports take no sql or columns")
			}
			continue
		case "view":
		default:
			r.err(p+".kind", "must be view or action")
			continue
		}
		if !exportRe.MatchString(e.Name) {
			r.err(p+".name", "export view names must be versioned, e.g. deals_v1")
		}
		if tables[e.Name] != nil {
			r.err(p+".name", "collides with a table name")
		}
		if len(e.Columns) == 0 {
			r.err(p+".columns", "declare the stable column contract")
		}
		for _, c := range e.Columns {
			if _, ok := PGType(c.Type); !ok || c.Type == "ref" || c.Type == "enum" {
				r.err(p+".columns."+c.Name, "invalid type %q", c.Type)
			}
		}
		if e.SQL == "" {
			r.err(p+".sql", "is required for view exports")
			continue
		}
		if rw, err := RewritePlaceholders(e.SQL, func(string) string { return "" }); err == nil && len(rw.Names) > 0 {
			r.err(p+".sql", "export views cannot take parameters")
			continue
		}
		if err := CheckSelect(e.SQL, viewAllowed); err != nil {
			r.err(p+".sql", "%v", err)
			continue
		}
	}
	for _, e := range m.AllExports() {
		if e.Kind == "view" {
			comp.Views[e.Name] = e.SQL
		}
	}
	if m.Kind == "dataset" && len(m.AllExports()) == 0 {
		r.warn("exports", "datasets are only useful when a table or view is protected or public")
	}
	r.Compiled = comp
	for _, a := range m.Actions {
		if a.AllowShared {
			r.warn("actions."+a.ID, "allow_shared lets cross-workspace share recipients run this action against the home workspace data; scope RLS with current_user_kind() = 'shared'")
		}
	}
	sort.SliceStable(r.Errors, func(i, j int) bool { return r.Errors[i].Path < r.Errors[j].Path })
	return r
}

// validateAgentMetadata warns about descriptions and ordering that make an
// app harder to use from an MCP client. Nothing here blocks a publish: the
// tool registry sanitizes and falls back at generation time.
func validateAgentMetadata(r *Result, m *Manifest) {
	if m.AgentMode() == AgentNone {
		return
	}
	for _, q := range m.Queries {
		if !m.QueryExposed(q) {
			continue
		}
		p := "queries." + q.ID
		if strings.TrimSpace(q.Description) == "" {
			r.warn(p+".description", "agent-exposed query has no description; agents fall back to the query id")
		} else if len([]rune(q.Description)) > MaxDescription {
			r.warn(p+".description", "agent descriptions are truncated to %d characters", MaxDescription)
		}
		if q.Connection == "" && !HasOrderBy(q.SQL) {
			r.warn(p+".sql", "agent-exposed query has no order by; agents page only ordered queries (unordered results come back as one truncated page)")
		}
		validateAgentArgDescriptions(r, p, q.Args)
	}
	for _, a := range m.Actions {
		if !m.ActionExposed(a) {
			continue
		}
		p := "actions." + a.ID
		if strings.TrimSpace(a.Description) == "" {
			r.warn(p+".description", "agent-exposed action has no description; agents fall back to the action id")
		} else if len([]rune(a.Description)) > MaxDescription {
			r.warn(p+".description", "agent descriptions are truncated to %d characters", MaxDescription)
		}
		validateAgentArgDescriptions(r, p, a.Args)
	}
}

func validateAgentArgDescriptions(r *Result, p string, args []*Arg) {
	for _, a := range args {
		if a.Source == "session" || strings.TrimSpace(a.Description) == "" {
			continue
		}
		if len([]rune(a.Description)) > MaxArgDescription {
			r.warn(p+".args."+a.Name+".description", "agent argument descriptions are truncated to %d characters", MaxArgDescription)
		}
	}
}

// HasOrderBy reports whether SQL declares a top-level ORDER BY clause. Agent
// paging is only enabled for ordered queries: LIMIT/OFFSET alone cannot promise
// stable pages, so an unordered query is returned as one truncated page
// instead.
//
// Only depth-0 ordering counts. An ORDER BY inside a window function, subquery,
// CTE, comment or string literal does not order the rows the query returns, and
// paging such a query would silently repeat or skip rows. When in doubt this
// returns false: no paging is safe, unstable paging is not.
func HasOrderBy(sql string) bool {
	s := maskSQLLiterals(sql)
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case 'o', 'O':
			if depth != 0 || !keywordAt(s, i, "order") {
				continue
			}
			j := i + len("order")
			spaced := false
			for j < len(s) && isSQLSpace(s[j]) {
				j++
				spaced = true
			}
			if spaced && keywordAt(s, j, "by") {
				return true
			}
		}
	}
	return false
}

// maskSQLLiterals replaces line comments, block comments, string literals,
// quoted identifiers and dollar-quoted bodies with spaces, keeping the length so
// parenthesis depth stays aligned. Newlines are preserved so line comments
// cannot join the tokens around them.
func maskSQLLiterals(sql string) string {
	b := []byte(sql)
	n := len(b)
	blank := func(from, to int) {
		if to > n {
			to = n
		}
		for k := from; k < to; k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < n; {
		switch {
		case b[i] == '-' && i+1 < n && b[i+1] == '-':
			j := i + 2
			for j < n && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case b[i] == '/' && i+1 < n && b[i+1] == '*':
			// Postgres block comments nest.
			depth, j := 0, i
			for j < n {
				if b[j] == '/' && j+1 < n && b[j+1] == '*' {
					depth++
					j += 2
					continue
				}
				if b[j] == '*' && j+1 < n && b[j+1] == '/' {
					depth--
					j += 2
					if depth == 0 {
						break
					}
					continue
				}
				j++
			}
			blank(i, j)
			i = j
		case b[i] == '\'' || b[i] == '"':
			quote := b[i]
			j := i + 1
			for j < n {
				if b[j] == quote {
					if j+1 < n && b[j+1] == quote {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			blank(i, j)
			i = j
		case b[i] == '$':
			// Dollar-quoted string: $$...$$ or $tag$...$tag$ (not $1 params).
			j := i + 1
			if j < n && b[j] != '$' {
				if !isIdentStart(b[j]) {
					i++
					continue
				}
				for j < n && isIdentChar(b[j]) {
					j++
				}
			}
			if j < n && b[j] == '$' {
				tag := string(b[i : j+1])
				if end := strings.Index(string(b[j+1:]), tag); end >= 0 {
					k := j + 1 + end + len(tag)
					blank(i, k)
					i = k
					continue
				}
			}
			i++
		default:
			i++
		}
	}
	return string(b)
}

// keywordAt reports whether kw starts at i and is not part of a longer
// identifier. The caller passes i at the first byte of the word.
func keywordAt(s string, i int, kw string) bool {
	if i < 0 || i+len(kw) > len(s) {
		return false
	}
	if !strings.EqualFold(s[i:i+len(kw)], kw) {
		return false
	}
	if i > 0 && isIdentChar(s[i-1]) {
		return false
	}
	if j := i + len(kw); j < len(s) && isIdentChar(s[j]) {
		return false
	}
	return true
}

func isSQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func validateColumn(r *Result, p string, c *Column, tables map[string]*Table) {
	if _, ok := PGType(c.Type); !ok {
		r.err(p+".type", "unknown type %q (use %s)", c.Type, strings.Join(ColumnTypes, ", "))
		return
	}
	if c.Type == "enum" {
		if len(c.Values) == 0 {
			r.err(p+".values", "enum columns need values")
		}
		for _, v := range c.Values {
			if v == "" || strings.ContainsAny(v, "'\\") {
				r.err(p+".values", "invalid enum value %q", v)
			}
		}
	} else if len(c.Values) > 0 {
		r.err(p+".values", "only enum columns take values")
	}
	if c.Type == "ref" {
		if tables[c.Table] == nil {
			r.err(p+".table", "ref columns need an existing table")
		}
		switch c.OnDelete {
		case "", "cascade", "set null", "restrict":
		default:
			r.err(p+".on_delete", "must be cascade, set null or restrict")
		}
	}
	if c.MaxLength < 0 || (c.MaxLength > 0 && c.Type != "text") {
		r.err(p+".max_length", "only valid for text columns")
	}
	if (c.Min != nil || c.Max != nil) && !isNumericType(c.Type) {
		r.err(p, "min/max only apply to numeric columns")
	}
	if c.Default != nil {
		if _, err := DefaultSQL(c); err != nil {
			r.err(p+".default", "%v", err)
		}
	}
}

func validateUploads(r *Result, m *Manifest) {
	hasFile := false
	for _, a := range m.Actions {
		for _, ar := range a.Args {
			if ar.Type == "file" {
				hasFile = true
			}
		}
	}
	if m.Uploads != nil && m.Uploads.Enabled {
		defRet := m.Uploads.Retention
		for name, slot := range m.Uploads.Slots {
			p := "uploads.slots." + name
			if slot == nil {
				r.err(p, "is required")
				continue
			}
			if _, err := MergeUploadPolicy(slot, &Arg{Type: "file", MimeTypes: slot.MimeTypes, Extensions: slot.Extensions, MaxBytes: slot.MaxBytes,
				MaxFilesPerActor: slot.MaxFilesPerActor, Retention: slot.Retention, AllowInternal: slot.AllowInternal, AllowExternal: slot.AllowExternal,
				AllowAnonymous: slot.AllowAnonymous, RequireLinkToken: slot.RequireLinkToken}, defRet); err != nil {
				r.err(p, "%v", err)
			}
			if _, err := parseRetention(slot.Retention); slot.Retention != "" && err != nil {
				r.err(p+".retention", "invalid duration")
			}
		}
		if defRet != "" {
			if _, err := parseRetention(defRet); err != nil {
				r.err("uploads.retention", "invalid duration")
			}
		}
	}
	if hasFile && (m.Uploads == nil || !m.Uploads.Enabled) {
		r.err("uploads.enabled", "must be true when actions declare file arguments")
	}
}

func validateArg(r *Result, p string, a *Arg, m *Manifest) {
	if a.Ref != "" && a.Type == "" {
		a.Type = "enum"
	}
	if a.Ref != "" {
		parts := strings.SplitN(a.Ref, ".", 2)
		var col *Column
		if len(parts) == 2 {
			if t := m.Table(parts[0]); t != nil {
				col = t.Column(parts[1])
			}
		}
		if col == nil || col.Type != "enum" {
			r.err(p+".ref", "must reference an enum column as table.column")
		} else {
			a.Values = col.Values
		}
	}
	if a.Type == "" {
		r.err(p+".type", "is required")
		return
	}
	if !contains(ArgTypes, a.Type) {
		r.err(p+".type", "unknown type %q (use %s)", a.Type, strings.Join(ArgTypes, ", "))
	}
	if a.Type == "enum" && len(a.Values) == 0 {
		r.err(p+".values", "enum args need values or ref")
	}
	if a.Source != "" && a.Source != "session" {
		r.err(p+".source", "only 'session' is supported")
	}
	if a.Type == "file" {
		if len(a.MimeTypes) == 0 {
			r.err(p+".mime_types", "file args need at least one MIME type")
		}
		if a.MaxBytes <= 0 {
			r.err(p+".max_bytes", "file args need max_bytes")
		}
		if a.Retention != "" {
			if _, err := parseRetention(a.Retention); err != nil {
				r.err(p+".retention", "invalid duration")
			}
		}
	}
	if a.Source == "session" {
		if _, ok := ReservedArgs[a.Name]; !ok {
			r.err(p+".source", "session args must be named user_id or user_email")
		}
	} else if _, ok := ReservedArgs[a.Name]; ok {
		r.err(p, "%s is injected from the session; it cannot be a client argument", a.Name)
	}
	if a.Default != nil {
		if _, err := (&Arg{Name: a.Name, Type: a.Type, Values: a.Values}).Coerce(a.Default); err != nil {
			r.err(p+".default", "%v", err)
		}
	}
}

var signNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func validateHook(r *Result, p string, a *Action, m *Manifest) {
	if a.Hook == nil {
		return
	}
	if a.Require != "" {
		r.warn(p+".require", "a hook has no user or groups: every call will be refused; remove require")
	}
	declared := false
	for _, sr := range m.Secrets {
		if sr != nil && sr.Name == a.Hook.Secret {
			declared = true
		}
	}
	if !declared {
		r.err(p+".hook.secret", "must name a secret declared under secrets:")
	}
	if a.Kind == "call_webhook" {
		r.err(p+".hook", "call_webhook actions cannot be hooks")
	}
	if a.AllowAnonymous || a.AllowExternal || a.AllowShared {
		r.err(p+".hook", "hook actions cannot set allow_anonymous, allow_external or allow_shared")
	}
	for _, e := range m.Exports {
		if e.Kind == "action" && e.Name == a.ID {
			r.err(p+".hook", "hook actions cannot be exported")
		}
	}
}

func validateAction(r *Result, p string, a *Action, m *Manifest, tables map[string]*Table, seqNames map[string]bool, allowed map[string]bool, comp *Compiled) {
	validateHook(r, p, a, m)
	if a.Kind == "call_webhook" && a.Request != nil && a.Request.Optional {
		r.err(p+".request.optional", "only after_commit webhooks can be optional")
	}
	switch a.Kind {
	case "transaction":
		validateTransactionAction(r, p, a, m, tables, seqNames, allowed, comp)
		return
	case "insert_data", "merge_data", "delete_data":
	case "call_webhook":
		if a.Request == nil || a.Request.URL == "" {
			r.err(p+".request.url", "is required")
		} else {
			if !strings.HasPrefix(a.Request.URL, "https://") && !strings.HasPrefix(a.Request.URL, "{{secret:") && !strings.HasPrefix(a.Request.URL, "http://") {
				r.err(p+".request.url", "must be an https URL or {{secret:name}}")
			}
			if strings.HasPrefix(a.Request.URL, "http://") {
				r.warn(p+".request.url", "plain http webhooks are only allowed in development")
			}
			switch strings.ToUpper(a.Request.Method) {
			case "", "GET", "POST", "PUT", "PATCH", "DELETE":
			default:
				r.err(p+".request.method", "unsupported method")
			}
			if a.Request.Sign != "" && !signNameRe.MatchString(a.Request.Sign) {
				r.err(p+".request.sign", "must be a secret name like crm_hook")
			}
		}
		for _, arg := range a.Args {
			validateArg(r, p+".args."+arg.Name, arg, m)
		}
		return
	default:
		r.err(p+".kind", "must be insert_data, merge_data, delete_data, call_webhook or transaction")
		return
	}
	t := tables[a.Table]
	if t == nil {
		r.err(p+".table", "unknown table %q", a.Table)
		return
	}
	if a.Kind != "insert_data" && len(a.Key) == 0 {
		a.Key = []string{"id"}
	}
	for _, k := range a.Key {
		if k != "id" && t.Column(k) == nil {
			r.err(p+".key", "unknown column %q", k)
		}
	}
	argNames := map[string]bool{}
	for _, arg := range a.Args {
		ap := p + ".args." + arg.Name
		argNames[arg.Name] = true
		var col *Column
		if arg.Name == "id" {
			col = &Column{Name: "id", Type: "uuid"}
		} else {
			col = t.Column(arg.Name)
		}
		if col == nil {
			r.err(ap, "%q is not a column of %s", arg.Name, a.Table)
			continue
		}
		if arg.Type == "" && arg.Ref == "" {
			switch col.Type {
			case "ref", "user":
				arg.Type = "uuid"
			default:
				if strings.HasPrefix(col.Type, "numeric") {
					arg.Type = "number"
				} else {
					arg.Type = col.Type
				}
			}
			if col.Type == "enum" {
				arg.Values = col.Values
			}
			if arg.MaxLength == 0 {
				arg.MaxLength = col.MaxLength
			}
			if arg.Min == nil {
				arg.Min = col.Min
			}
			if arg.Max == nil {
				arg.Max = col.Max
			}
		}
		validateArg(r, ap, arg, m)
	}
	for _, k := range a.Key {
		if !argNames[k] {
			r.err(p+".args", "key column %q must be an argument", k)
		}
	}
	if a.Kind == "insert_data" {
		for _, c := range t.Columns {
			if c.Required && c.Default == nil && !argNames[c.Name] {
				r.err(p+".args", "required column %q has no default and is missing from args", c.Name)
			}
		}
	}
}

// DefaultSQL renders a column default as SQL.
func DefaultSQL(c *Column) (string, error) {
	switch d := c.Default.(type) {
	case string:
		switch d {
		case "$user_id":
			if c.Type != "user" && c.Type != "uuid" {
				return "", fmt.Errorf("$user_id only fits user or uuid columns")
			}
			return "flutics_rt.current_user_id()", nil
		case "$user_email":
			return "flutics_rt.current_user_email()", nil
		case "$now":
			if c.Type != "timestamp" {
				return "", fmt.Errorf("$now only fits timestamp columns")
			}
			return "now()", nil
		case "$today":
			if c.Type != "date" {
				return "", fmt.Errorf("$today only fits date columns")
			}
			return "current_date", nil
		}
		if strings.HasPrefix(d, "$") {
			return "", fmt.Errorf("unknown default %q (use $user_id, $user_email, $now or $today)", d)
		}
		if c.Type == "enum" && !contains(c.Values, d) {
			return "", fmt.Errorf("default %q is not one of the enum values", d)
		}
		pt, _ := PGType(c.Type)
		if c.Type != "text" && c.Type != "enum" {
			a := &Arg{Name: c.Name, Type: c.Type}
			if c.Type == "ref" || c.Type == "user" {
				a.Type = "uuid"
			}
			if _, err := a.Coerce(d); err != nil {
				return "", err
			}
		}
		return QuoteLiteral(d) + "::" + pt, nil
	case bool:
		if c.Type != "boolean" {
			return "", fmt.Errorf("boolean default on %s column", c.Type)
		}
		return fmt.Sprint(d), nil
	case int, int64, float64:
		if !isNumericType(c.Type) {
			return "", fmt.Errorf("numeric default on %s column", c.Type)
		}
		if f, ok := d.(float64); ok { // a stored manifest has 5000000 as a float64, which prints as 5e+06
			return strconv.FormatFloat(f, 'f', -1, 64), nil
		}
		return fmt.Sprint(d), nil
	}
	return "", fmt.Errorf("unsupported default value")
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

var targetRe = regexp.MustCompile(`^(app|workspace):[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

func validateVisibility(r *Result, p, vis string, share []string, table bool) {
	switch vis {
	case "", Private, Protected, Public:
	default:
		r.err(p+".visibility", "must be private, protected or public")
	}
	if len(share) > 0 && vis != Protected {
		r.err(p+".share_with", "share_with only applies to protected visibility")
	}
	for i, t := range share {
		if !targetRe.MatchString(t) {
			r.err(fmt.Sprintf("%s.share_with[%d]", p, i), "must be app:<slug> or workspace:<slug>")
		}
	}
	_ = table
}

func validateTransactionAction(r *Result, p string, a *Action, m *Manifest, tables map[string]*Table, seqNames map[string]bool, allowed map[string]bool, comp *Compiled) {
	if a.Table != "" || a.Request != nil {
		r.err(p, "transaction actions use assertions and mutations, not table or request")
	}
	if a.Require != "" && !groupSlugRe.MatchString(a.Require) {
		r.err(p+".require", "must be a workspace group slug like finance-approvers")
	}
	argMap := map[string]*Arg{}
	for _, ar := range a.Args {
		validateArg(r, p+".args."+ar.Name, ar, m)
		argMap[ar.Name] = ar
	}
	hasEmail := false // an email-only transaction is the platform send-email action
	for _, st := range a.AfterCommit {
		hasEmail = hasEmail || (st != nil && st.Email != nil)
	}
	if len(a.Assertions) == 0 && len(a.Mutations) == 0 && !hasEmail {
		r.err(p, "needs at least one assertion, mutation or after_commit email")
	}
	ct := &CompiledTransaction{Assertions: []*CompiledAssertion{}}
	seenAssert := map[string]bool{}
	for i, as := range a.Assertions {
		ap := fmt.Sprintf("%s.assertions[%d]", p, i)
		if as.ID != "" {
			ap = p + ".assertions." + as.ID
		}
		if !identRe.MatchString(as.ID) {
			r.err(ap+".id", "assertion ids must be lowercase identifiers")
		}
		if seenAssert[as.ID] {
			r.err(ap, "duplicate assertion id")
		}
		seenAssert[as.ID] = true
		if strings.TrimSpace(as.SQL) == "" {
			r.err(ap+".sql", "is required")
			continue
		}
		if as.Error == nil || as.Error.Code == "" || as.Error.Message == "" {
			r.err(ap+".error", "needs code and message")
		}
		typeOf := func(name string) string {
			if ar := argMap[name]; ar != nil {
				return ArgPGType(ar.Type)
			}
			return ""
		}
		rw, err := RewritePlaceholders(as.SQL, typeOf)
		if err != nil {
			r.err(ap+".sql", "%v", err)
			continue
		}
		for _, n := range rw.Names {
			if argMap[n] == nil {
				r.err(ap+".sql", "placeholder :%s is not declared in args", n)
			}
		}
		if err := CheckAssertSelect(rw.SQL, allowed); err != nil {
			r.err(ap+".sql", "%v", err)
			continue
		}
		ct.Assertions = append(ct.Assertions, &CompiledAssertion{Assertion: as, SQL: rw.SQL, Params: rw.Names})
	}
	stepVars := map[string]bool{"now": true, "today": true}
	for i, mu := range a.Mutations {
		mp := fmt.Sprintf("%s.mutations[%d]", p, i)
		switch mu.Kind {
		case "sequence.next":
			if !seqNames[mu.Sequence] {
				r.err(mp+".sequence", "sequence %q is not declared in sequences:", mu.Sequence)
			}
			if !identRe.MatchString(mu.Into) {
				r.err(mp+".into", "must be a lowercase identifier to bind the formatted value")
			} else {
				stepVars[mu.Into] = true
			}
		case "insert", "merge":
			if len(mu.Set) > 0 {
				r.err(mp+".set", "is only valid on update; use args: for %s", mu.Kind)
			}
			if mu.Into != "" {
				if mu.Kind != "insert" {
					r.err(mp+".into", "only insert and sequence.next mutations support into")
				} else if !identRe.MatchString(mu.Into) {
					r.err(mp+".into", "must be a lowercase identifier to bind the inserted row id")
				} else {
					stepVars[mu.Into] = true
				}
			}
			validateMutationTable(r, mp, mu, tables)
			if mu.Kind == "merge" && len(mu.Key) == 0 {
				mu.Key = []string{"id"}
			}
			for k, v := range mu.Args {
				if err := validateMutationValue(r, mp+".args."+k, k, v, tables[mu.Table], argMap, stepVars); err != nil {
					r.err(mp+".args."+k, "%v", err)
				}
			}
			for varName := range mu.Capture {
				stepVars[varName] = true
			}
		case "update":
			if mu.Into != "" {
				r.err(mp+".into", "only insert and sequence.next mutations support into")
			}
			validateMutationTable(r, mp, mu, tables)
			if strings.TrimSpace(mu.Where) == "" {
				r.err(mp+".where", "is required")
			} else if err := validateMutationWhere(r, mp+".where", mu.Table, mu.Where, allowed, argMap, stepVars); err != nil {
				r.err(mp+".where", "%v", err)
			}
			if len(mu.Set) == 0 {
				r.err(mp+".set", "is required")
			}
			for k, v := range mu.Set {
				if err := validateMutationValue(r, mp+".set."+k, k, v, tables[mu.Table], argMap, stepVars); err != nil {
					r.err(mp+".set."+k, "%v", err)
				}
			}
			for varName := range mu.Capture {
				stepVars[varName] = true
			}
		case "delete":
			if mu.Into != "" {
				r.err(mp+".into", "only insert and sequence.next mutations support into")
			}
			validateMutationTable(r, mp, mu, tables)
			if strings.TrimSpace(mu.Where) == "" {
				r.err(mp+".where", "is required")
			} else if err := validateMutationWhere(r, mp+".where", mu.Table, mu.Where, allowed, argMap, stepVars); err != nil {
				r.err(mp+".where", "%v", err)
			}
		case "transition":
			if mu.Into != "" {
				r.err(mp+".into", "only insert and sequence.next mutations support into")
			}
			if comp.StateMachines[mu.Machine] == nil {
				r.err(mp+".machine", "unknown state machine %q", mu.Machine)
			}
			if strings.HasPrefix(mu.Event, ":") {
				name := strings.TrimPrefix(mu.Event, ":")
				if argMap[name] == nil && !stepVars[name] {
					r.err(mp+".event", "unknown bind :%s", name)
				}
			} else if !identRe.MatchString(mu.Event) {
				r.err(mp+".event", "must be a lowercase identifier or :bind")
			}
			if mu.Row != "" && !identRe.MatchString(mu.Row) {
				r.err(mp+".row", "must be a bind name like invoice_id")
			}
		default:
			r.err(mp+".kind", "must be sequence.next, insert, merge, update, delete or transition")
		}
	}
	if a.Audit != nil {
		if strings.TrimSpace(a.Audit.Event) == "" {
			r.err(p+".audit.event", "is required")
		}
		for k, v := range a.Audit.Payload {
			if err := validateMutationValue(r, p+".audit.payload."+k, k, v, nil, argMap, stepVars); err != nil {
				r.err(p+".audit.payload."+k, "%v", err)
			}
		}
	}
	for i, step := range a.AfterCommit {
		sp := fmt.Sprintf("%s.after_commit[%d]", p, i)
		if step.Email != nil {
			if len(step.Email.To) == 0 && step.Email.ToQuery == "" {
				r.err(sp+".to", "to or to_query is required")
			}
			if a.AllowAnonymous || a.AllowExternal || m.Access.Public || m.Access.External {
				for _, raw := range append(append(step.Email.To, step.Email.Cc...), step.Email.Bcc...) {
					if EmailRecipientUsesForbiddenTemplateKey(raw) {
						r.err(sp+".to", "anonymous or external actions cannot use dynamic email recipients")
					}
				}
			}
			continue
		}
		if step.Webhook == nil || step.Webhook.URL == "" {
			r.err(sp+".webhook.url", "is required")
			continue
		}
		if !strings.HasPrefix(step.Webhook.URL, "https://") && !strings.HasPrefix(step.Webhook.URL, "{{secret:") && !strings.HasPrefix(step.Webhook.URL, "http://") {
			r.err(sp+".webhook.url", "must be an https URL or {{secret:name}}")
		}
	}
	validateEmits(r, p, a, m, stepVars, allowed, comp)
	validatePublishes(r, p, a, m, stepVars, allowed, comp)
	validateCaches(r, p, a, m, stepVars, allowed, comp)
	comp.Transactions[a.ID] = ct
}

func validateStateMachine(r *Result, m *Manifest, tables map[string]*Table, sm *StateMachine, comp *Compiled) {
	p := "state_machines." + sm.ID
	if !identRe.MatchString(sm.ID) {
		r.err(p, "state machine ids must be lowercase identifiers")
	}
	t := tables[sm.Table]
	if t == nil {
		r.err(p+".table", "unknown table %q", sm.Table)
		return
	}
	col := t.Column(sm.Field)
	if col == nil {
		r.err(p+".field", "unknown column %q", sm.Field)
		return
	}
	if col.Type != "enum" || len(col.Values) == 0 {
		r.err(p+".field", "must be an enum column with values")
		return
	}
	allowed := map[string]bool{}
	for _, v := range col.Values {
		allowed[v] = true
	}
	if len(sm.Transitions) == 0 {
		r.err(p+".transitions", "is required")
	}
	for from, evs := range sm.Transitions {
		if !allowed[from] {
			r.err(p+".transitions."+from, "unknown source state %q", from)
		}
		for ev, to := range evs {
			if !identRe.MatchString(ev) {
				r.err(p+".transitions."+from+"."+ev, "event must be a lowercase identifier")
			}
			if !allowed[to] {
				r.err(p+".transitions."+from+"."+ev, "unknown target state %q", to)
			}
		}
	}
	comp.StateMachines[sm.ID] = &CompiledStateMachine{Machine: sm, States: allowed}
}

func validateMutationTable(r *Result, p string, mu *Mutation, tables map[string]*Table) {
	if mu.Table == "" {
		r.err(p+".table", "is required")
		return
	}
	if tables[mu.Table] == nil {
		r.err(p+".table", "unknown table %q", mu.Table)
	}
}

func validateMutationWhere(r *Result, path, table, where string, allowed map[string]bool, argMap map[string]*Arg, stepVars map[string]bool) error {
	typeOf := func(name string) string {
		if stepVars[name] {
			if name == "now" {
				return "timestamptz"
			}
			if name == "today" {
				return "date"
			}
			return "text"
		}
		if ar := argMap[name]; ar != nil {
			return ArgPGType(ar.Type)
		}
		return ""
	}
	rw, err := RewritePlaceholders(where, typeOf)
	if err != nil {
		return err
	}
	for _, n := range rw.Names {
		if argMap[n] == nil && !stepVars[n] {
			return fmt.Errorf("placeholder :%s is not declared", n)
		}
	}
	full := "select 1 from " + quoteIdent(table) + " where (" + rw.SQL + ")"
	return CheckSelect(full, allowed)
}

func validateMutationValue(r *Result, path, colName string, v any, t *Table, argMap map[string]*Arg, stepVars map[string]bool) error {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, ":") {
			name := strings.TrimPrefix(x, ":")
			if argMap[name] == nil && !stepVars[name] {
				return fmt.Errorf("unknown bind :%s", name)
			}
			return nil
		}
		if t != nil {
			c := t.Column(colName)
			if c == nil && colName != "id" {
				return fmt.Errorf("%q is not a column", colName)
			}
			if c != nil && x == "$user_id" && c.Type != "user" && c.Type != "uuid" && c.Type != "text" {
				return fmt.Errorf("$user_id only fits user, uuid or text columns")
			}
			if c != nil && x == "$user_email" && c.Type != "text" {
				return fmt.Errorf("$user_email only fits text columns")
			}
		}
		return nil
	case map[string]any:
		if inc, ok := x["increment"]; ok {
			if t == nil || t.Column(colName) == nil {
				return fmt.Errorf("increment on unknown column")
			}
			switch inc.(type) {
			case int, int64, float64:
			default:
				return fmt.Errorf("increment must be a number")
			}
			return nil
		}
		if raw, ok := x["concat"]; ok {
			list, ok := raw.([]any)
			if !ok {
				return fmt.Errorf("concat expects a list")
			}
			for _, p := range list {
				if err := validateMutationValue(r, path, colName, p, t, argMap, stepVars); err != nil {
					return err
				}
			}
			return nil
		}
		return fmt.Errorf("unsupported value shape")
	default:
		if t != nil && t.Column(colName) == nil && colName != "id" {
			return fmt.Errorf("%q is not a column", colName)
		}
		return nil
	}
}
