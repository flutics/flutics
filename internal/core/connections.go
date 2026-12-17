package core

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

// ConnectionInfo is a registered external connection. The OAuth client secret
// is write-only: only HasSecret is ever returned.
type ConnectionInfo struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Kind             string    `json:"kind"`
	Account          string    `json:"account"`
	AuthMethod       string    `json:"auth_method"`
	RequireGroup     string    `json:"require_group"`
	AllowedRoles     []string  `json:"allowed_roles"`
	OAuthClientID    string    `json:"oauth_client_id,omitempty"`
	HasSecret        bool      `json:"has_secret"`
	DefaultRole      string    `json:"default_role"`
	DefaultWarehouse string    `json:"default_warehouse"`
	Warehouses       []string  `json:"warehouses"`
	UpdatedAt        time.Time `json:"updated_at"`
	UpdatedBy        string    `json:"updated_by,omitempty"`
	UsedBy           []AppName `json:"used_by"`
}

// AppName identifies an app that references a connection.
type AppName struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// ConnectionInput creates or updates a connection. An empty OAuthClientSecret
// keeps the stored one. Name and kind are fixed after creation.
type ConnectionInput struct {
	Name              string   `json:"name"`
	Kind              string   `json:"kind"`
	Account           string   `json:"account"`
	OAuthClientID     string   `json:"oauth_client_id"`
	OAuthClientSecret string   `json:"oauth_client_secret"`
	DefaultRole       string   `json:"default_role"`
	DefaultWarehouse  string   `json:"default_warehouse"`
	Warehouses        []string `json:"warehouses"`
}

// Snowflake account identifiers: orgname-account, or a locator with region
// (xy12345.eu-central-1.aws).
var sfAccountRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{1,254}$`)
var connNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// normalizeSnowflakeAccount accepts a pasted account URL or host
// (https://myorg-myacct.snowflakecomputing.com/) and keeps the identifier.
func normalizeSnowflakeAccount(a string) string {
	a = strings.TrimSpace(a)
	if i := strings.Index(a, "://"); i >= 0 {
		a = a[i+3:]
	}
	if i := strings.IndexAny(a, "/?#"); i >= 0 {
		a = a[:i]
	}
	if l := strings.ToLower(a); strings.HasSuffix(l, ".snowflakecomputing.com") {
		a = a[:len(a)-len(".snowflakecomputing.com")]
	}
	return a
}

func (in *ConnectionInput) normalize(creating bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Account = normalizeSnowflakeAccount(in.Account)
	in.OAuthClientID = strings.TrimSpace(in.OAuthClientID)
	in.DefaultRole = strings.TrimSpace(in.DefaultRole)
	in.DefaultWarehouse = strings.TrimSpace(in.DefaultWarehouse)
	if creating {
		if !connNameRe.MatchString(in.Name) {
			return errf(400, "name must be a lowercase identifier (letters, digits, underscores)")
		}
		if in.Kind == "" {
			in.Kind = "snowflake"
		}
		if in.Kind != "snowflake" {
			return errf(400, "kind must be snowflake")
		}
	}
	if !sfAccountRe.MatchString(in.Account) {
		return errf(400, "account must be a Snowflake account identifier, e.g. myorg-myaccount")
	}
	if in.OAuthClientID == "" {
		return errf(400, "OAuth client ID is required")
	}
	for _, f := range []struct{ name, v string }{{"default role", in.DefaultRole}, {"default warehouse", in.DefaultWarehouse}} {
		if f.v != "" && !manifest.ValidSnowflakeIdent(f.v) {
			return errf(400, "%s must be an unquoted Snowflake identifier", f.name)
		}
	}
	whs := []string{}
	seen := map[string]bool{}
	for _, w := range in.Warehouses {
		w = strings.TrimSpace(w)
		if w == "" || seen[strings.ToUpper(w)] {
			continue
		}
		if !manifest.ValidSnowflakeIdent(w) {
			return errf(400, "warehouse %q is not an unquoted Snowflake identifier", w)
		}
		seen[strings.ToUpper(w)] = true
		whs = append(whs, w)
	}
	in.Warehouses = whs
	if in.DefaultWarehouse != "" && len(whs) > 0 && !seen[strings.ToUpper(in.DefaultWarehouse)] {
		return errf(400, "the default warehouse must be in the allowed warehouses")
	}
	return nil
}

const connSelect = `select c.id, wc.alias, c.kind, c.account, c.auth_method, wc.require_group, wc.allowed_roles,
	c.oauth_client_id,
	(c.oauth_client_secret_enc is not null or c.oauth_client_secret_secret <> ''), c.default_role,
	c.default_warehouse, c.warehouses, c.updated_at, coalesce(u.name, '')
	from flutics.workspace_connections wc
	join flutics.connections c on c.id = wc.connection_id
	left join flutics.users u on u.id = c.updated_by`

// ListConnections returns a workspace's connections with the apps that use them.
func (s *Service) ListConnections(ctx context.Context, wsID string) ([]*ConnectionInfo, error) {
	rows, err := s.DB.Query(ctx, connSelect+` where wc.workspace_id = $1 order by wc.alias`, wsID)
	if err != nil {
		return nil, err
	}
	out := []*ConnectionInfo{}
	byName := map[string]*ConnectionInfo{}
	for rows.Next() {
		c := &ConnectionInfo{UsedBy: []AppName{}}
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Account, &c.AuthMethod, &c.RequireGroup, &c.AllowedRoles, &c.OAuthClientID, &c.HasSecret, &c.DefaultRole, &c.DefaultWarehouse,
			&c.Warehouses, &c.UpdatedAt, &c.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
		byName[c.Name] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	used, err := s.connectionUsers(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for name, apps := range used {
		if c := byName[name]; c != nil {
			c.UsedBy = apps
		}
	}
	return out, nil
}

// connectionUsers maps connection names to the apps whose live manifest declares them.
func (s *Service) connectionUsers(ctx context.Context, wsID string) (map[string][]AppName, error) {
	rows, err := s.DB.Query(ctx, `select a.slug, a.name, v.manifest from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id
		where a.workspace_id = $1 and jsonb_array_length(coalesce(v.manifest->'connections', '[]')) > 0 order by a.name`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]AppName{}
	for rows.Next() {
		var slug, name string
		var mj []byte
		if err := rows.Scan(&slug, &name, &mj); err != nil {
			return nil, err
		}
		m, err := manifest.FromJSON(mj)
		if err != nil {
			continue
		}
		for _, c := range m.Connections {
			out[c.Name] = append(out[c.Name], AppName{slug, name})
		}
	}
	return out, rows.Err()
}

func (s *Service) getConnection(ctx context.Context, wsID, id string) (*ConnectionInfo, error) {
	if !uuidLike(id) {
		return nil, ErrNotFound
	}
	c := &ConnectionInfo{UsedBy: []AppName{}}
	err := s.DB.QueryRow(ctx, connSelect+` where wc.workspace_id = $1 and c.id = $2`, wsID, id).Scan(&c.ID, &c.Name, &c.Kind, &c.Account, &c.AuthMethod, &c.RequireGroup, &c.AllowedRoles,
		&c.OAuthClientID, &c.HasSecret, &c.DefaultRole, &c.DefaultWarehouse, &c.Warehouses, &c.UpdatedAt, &c.UpdatedBy)
	if noRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	used, err := s.connectionUsers(ctx, wsID)
	if err != nil {
		return nil, err
	}
	if u := used[c.Name]; u != nil {
		c.UsedBy = u
	}
	return c, nil
}

// checkConnections resolves every declared connection and Snowflake query
// against the workspace registry so publishing fails with a clear message.
func (s *Service) checkConnections(ctx context.Context, wsID string, m *manifest.Manifest) error {
	if len(m.Connections) == 0 {
		return nil
	}
	reg := map[string]*ConnectionInfo{}
	authMethod := map[string]string{}
	connAllowedRoles := map[string][]string{}
	rows, err := s.DB.Query(ctx, connSelect+` where wc.workspace_id = $1`, wsID)
	if err != nil {
		return err
	}
	for rows.Next() {
		c := &ConnectionInfo{}
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Account, &c.AuthMethod, &c.RequireGroup, &c.AllowedRoles, &c.OAuthClientID, &c.HasSecret, &c.DefaultRole, &c.DefaultWarehouse,
			&c.Warehouses, &c.UpdatedAt, &c.UpdatedBy); err != nil {
			rows.Close()
			return err
		}
		reg[c.Name] = c
	}
	rows.Close()
	arows, err := s.DB.Query(ctx, `select wc.alias, c.auth_method, c.allowed_roles from flutics.workspace_connections wc join flutics.connections c on c.id = wc.connection_id where wc.workspace_id = $1`, wsID)
	if err != nil {
		return err
	}
	for arows.Next() {
		var alias, method string
		var roles []string
		if err := arows.Scan(&alias, &method, &roles); err != nil {
			arows.Close()
			return err
		}
		authMethod[alias] = method
		connAllowedRoles[alias] = roles
	}
	arows.Close()
	problems := []string{}
	for _, d := range m.Connections {
		c := reg[d.Name]
		if c == nil {
			problems = append(problems, "connection "+d.Name+" is not registered in this workspace (Settings > Connections)")
		} else if c.Kind != d.Kind {
			problems = append(problems, "connection "+d.Name+" is a "+c.Kind+" connection, not "+d.Kind)
		}
	}
	for _, q := range m.Queries {
		c := reg[q.Connection]
		if q.Connection == "" || c == nil {
			continue
		}
		if authMethod[q.Connection] == "keypair" {
			if q.AllowExternal {
				problems = append(problems, "query "+q.ID+": allow_external is not allowed with keypair Snowflake connections")
			}
			if q.AllowAnonymous {
				problems = append(problems, "query "+q.ID+": allow_anonymous is not allowed with keypair Snowflake connections")
			}
			role := strings.TrimSpace(q.Role)
			if role == "" {
				role = strings.TrimSpace(c.DefaultRole)
			}
			if role == "" {
				problems = append(problems, "query "+q.ID+": role is required for keypair Snowflake connections")
			} else if allowed := connAllowedRoles[q.Connection]; len(allowed) > 0 && !containsFold(allowed, role) {
				problems = append(problems, "query "+q.ID+": role "+role+" is not in the connection allowed_roles")
			}
		}
		wh := q.Warehouse
		if wh == "" {
			wh = c.DefaultWarehouse
		}
		if wh == "" {
			problems = append(problems, "query "+q.ID+": no warehouse; set warehouse on the query or a default warehouse on "+c.Name)
			continue
		}
		if len(c.Warehouses) > 0 && !containsFold(c.Warehouses, wh) {
			problems = append(problems, "query "+q.ID+": warehouse "+wh+" is not allowed on "+c.Name+" (allowed: "+strings.Join(c.Warehouses, ", ")+")")
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return errf(422, "%s", strings.Join(problems, "; "))
	}
	return nil
}

func containsFold(xs []string, s string) bool {
	for _, x := range xs {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
