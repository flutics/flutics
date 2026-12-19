package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/core"
	tenantorg "github.com/flutics/flutics/internal/org"
)

// SCIM 2.0 (RFC 7643/7644) for Users and Groups, authenticated with a per-workspace
// bearer token. SCIM groups become Flutics groups (source=scim) whose membership is
// read-only in the UI; admins bind roles to them.

const (
	scimUser   = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroup  = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimList   = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimError  = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimPatch  = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
	scimMaxPer = 200
)

type scimCtx struct {
	w     http.ResponseWriter
	r     *http.Request
	wsID  string
	ws    *core.Workspace // nil for an instance token
	inst  bool
	orgID string
	s     *Server
}

func (s *Server) mountSCIM(mux *http.ServeMux) {
	h := func(f func(*scimCtx) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !s.Svc.Limiter.Allow(r.Context(), "scim:"+s.clientIP(r), 1200, time.Minute) {
				scimErr(w, 429, "too many requests")
				return
			}
			wsID, err := s.Svc.SCIMWorkspace(r.Context(), strings.TrimSpace(tok))
			if tok == "" || err != nil {
				scimErr(w, 401, "invalid bearer token")
				return
			}
			c := &scimCtx{w: w, r: r, wsID: wsID, s: s, inst: wsID == ""}
			if c.inst {
				if s.Svc.Cfg.Cell.Mode {
					ro, ok := core.RequestOrgFrom(r.Context())
					if !ok {
						scimErr(w, 401, "invalid bearer token")
						return
					}
					c.orgID = ro.ID.String()
				} else {
					org, err := s.Svc.DefaultOrgID(r.Context())
					if err != nil {
						scimErr(w, 500, "internal error")
						return
					}
					c.orgID = org
				}
			} else if c.ws, err = s.Svc.GetWorkspace(r.Context(), wsID); err != nil {
				scimErr(w, 401, "invalid bearer token")
				return
			}
			if err := f(c); err != nil {
				if e, ok := core.AsError(err); ok {
					scimErr(w, e.Status, e.Msg)
					return
				}
				s.log.Error("scim", "err", err)
				scimErr(w, 500, "internal error")
			}
		}
	}
	mux.HandleFunc("GET /scim/v2/ServiceProviderConfig", h(scimSPC))
	mux.HandleFunc("GET /scim/v2/ResourceTypes", h(scimResourceTypes))
	mux.HandleFunc("GET /scim/v2/Schemas", h(scimSchemas))
	mux.HandleFunc("GET /scim/v2/Users", h(scimListUsers))
	mux.HandleFunc("POST /scim/v2/Users", h(scimCreateUser))
	mux.HandleFunc("GET /scim/v2/Users/{id}", h(scimGetUser))
	mux.HandleFunc("PUT /scim/v2/Users/{id}", h(scimPutUser))
	mux.HandleFunc("PATCH /scim/v2/Users/{id}", h(scimPatchUser))
	mux.HandleFunc("DELETE /scim/v2/Users/{id}", h(scimDeleteUser))
	mux.HandleFunc("GET /scim/v2/Groups", h(scimListGroups))
	mux.HandleFunc("POST /scim/v2/Groups", h(scimCreateGroup))
	mux.HandleFunc("GET /scim/v2/Groups/{id}", h(scimGetGroup))
	mux.HandleFunc("PUT /scim/v2/Groups/{id}", h(scimPutGroup))
	mux.HandleFunc("PATCH /scim/v2/Groups/{id}", h(scimPatchGroup))
	mux.HandleFunc("DELETE /scim/v2/Groups/{id}", h(scimDeleteGroup))
}

func scimErr(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"schemas": []string{scimError}, "status": strconv.Itoa(status), "detail": detail})
}

func (c *scimCtx) json(status int, v any) error {
	c.w.Header().Set("Content-Type", "application/scim+json")
	c.w.WriteHeader(status)
	return json.NewEncoder(c.w).Encode(v)
}

func (c *scimCtx) bind(v any) error {
	b, err := io.ReadAll(io.LimitReader(c.r.Body, 1<<20))
	if err != nil || json.Unmarshal(b, v) != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON"}
	}
	return nil
}

func (c *scimCtx) base() string { return requestOrigin(c.s, c.r) + scimBasePath(c.r) }

func scimSPC(c *scimCtx) error {
	return c.json(200, map[string]any{
		"schemas":               []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":                 map[string]bool{"supported": true},
		"bulk":                  map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":                map[string]any{"supported": true, "maxResults": scimMaxPer},
		"changePassword":        map[string]bool{"supported": false},
		"sort":                  map[string]bool{"supported": false},
		"etag":                  map[string]bool{"supported": false},
		"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "OAuth Bearer Token", "description": "Per-workspace SCIM token", "primary": true}},
	})
}

func scimResourceTypes(c *scimCtx) error {
	rt := func(name, schema string) map[string]any {
		return map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": name, "name": name,
			"endpoint": "/" + name + "s", "schema": schema, "meta": map[string]string{"resourceType": "ResourceType", "location": c.base() + "/ResourceTypes/" + name}}
	}
	return c.json(200, map[string]any{"schemas": []string{scimList}, "totalResults": 2, "startIndex": 1, "itemsPerPage": 2,
		"Resources": []any{rt("User", scimUser), rt("Group", scimGroup)}})
}

func scimSchemas(c *scimCtx) error {
	attr := func(name, typ string, req bool) map[string]any {
		return map[string]any{"name": name, "type": typ, "multiValued": false, "required": req, "mutability": "readWrite", "returned": "default", "uniqueness": "none"}
	}
	return c.json(200, map[string]any{"schemas": []string{scimList}, "totalResults": 2, "startIndex": 1, "itemsPerPage": 2, "Resources": []any{
		map[string]any{"id": scimUser, "name": "User", "attributes": []any{attr("userName", "string", true), attr("displayName", "string", false), attr("active", "boolean", false), attr("externalId", "string", false)}},
		map[string]any{"id": scimGroup, "name": "Group", "attributes": []any{attr("displayName", "string", true), attr("externalId", "string", false)}},
	}})
}

// ---- users ----

type scimName struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type scimEmail struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary bool   `json:"primary,omitempty"`
}

type scimUserIn struct {
	UserName    string      `json:"userName"`
	ExternalID  *string     `json:"externalId"`
	DisplayName string      `json:"displayName"`
	Name        scimName    `json:"name"`
	Emails      []scimEmail `json:"emails"`
	Active      any         `json:"active"`
}

func (u scimUserIn) email() string {
	for _, e := range u.Emails {
		if e.Primary && e.Value != "" {
			return e.Value
		}
	}
	if strings.Contains(u.UserName, "@") {
		return u.UserName
	}
	if len(u.Emails) > 0 {
		return u.Emails[0].Value
	}
	return u.UserName
}

func (u scimUserIn) displayName() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	if u.Name.Formatted != "" {
		return u.Name.Formatted
	}
	return strings.TrimSpace(u.Name.GivenName + " " + u.Name.FamilyName)
}

func scimBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		x, err := strconv.ParseBool(strings.ToLower(b))
		return x, err == nil
	}
	return false, false
}

// scope returns the workspace id for a workspace token, or the empty string for
// an instance token, which is the value every core call treats as instance scope.
func (c *scimCtx) scope() string { return c.wsID }

// org resolves the tenant a SCIM user belongs to: the token's workspace, or the
// default org for an instance token.
func (c *scimCtx) org(ctx context.Context) (string, error) {
	if c.inst {
		return c.orgID, nil
	}
	w, err := c.s.Svc.GetWorkspace(ctx, c.wsID)
	if err != nil {
		return "", err
	}
	return w.OrgID, nil
}

func (c *scimCtx) userResource(u *core.User) map[string]any {
	given, family, _ := strings.Cut(u.Name, " ")
	groups := []map[string]string{}
	if c.inst {
		// The directory's own groups, so the IdP sees what it provisioned.
		if rows, err := c.s.Svc.DB.Query(c.r.Context(), `select g.id::text, g.display_name
			from flutics.idp_group_members gm join flutics.idp_groups g on g.id = gm.group_id
			where gm.user_id = $1 order by lower(g.display_name)`, u.ID); err == nil {
			for rows.Next() {
				var id, n string
				rows.Scan(&id, &n)
				groups = append(groups, map[string]string{"value": id, "display": n, "$ref": c.base() + "/Groups/" + id})
			}
			rows.Close()
		}
	} else if rows, err := c.s.Svc.DB.Query(c.r.Context(), `select g.id, g.name from flutics.group_members gm join flutics.groups g on g.id = gm.group_id where gm.user_id = $1 and g.workspace_id = $2`, u.ID, c.wsID); err == nil {
		for rows.Next() {
			var id, n string
			rows.Scan(&id, &n)
			groups = append(groups, map[string]string{"value": id, "display": n, "$ref": c.base() + "/Groups/" + id})
		}
		rows.Close()
	}
	r := map[string]any{
		"schemas": []string{scimUser}, "id": u.ID, "userName": u.Email, "displayName": u.Name,
		"name":   scimName{Formatted: u.Name, GivenName: given, FamilyName: family},
		"emails": []scimEmail{{Value: u.Email, Type: "work", Primary: true}}, "active": u.Status == "active", "groups": groups,
		"meta": map[string]any{"resourceType": "User", "created": u.CreatedAt.UTC().Format(time.RFC3339), "lastModified": u.CreatedAt.UTC().Format(time.RFC3339), "location": c.base() + "/Users/" + u.ID},
	}
	if u.ExternalID != nil {
		r["externalId"] = *u.ExternalID
	}
	return r
}

var scimFilterRe = regexp.MustCompile(`(?i)^\s*(\w+(?:\.\w+)?)\s+eq\s+"((?:[^"\\]|\\.)*)"\s*$`)

func parseFilter(f string) (attr, val string, err error) {
	if f == "" {
		return "", "", nil
	}
	m := scimFilterRe.FindStringSubmatch(f)
	if m == nil {
		return "", "", &core.Error{Status: 400, Msg: "unsupported filter; only `attr eq \"value\"` is supported"}
	}
	return strings.ToLower(m[1]), strings.ReplaceAll(m[2], `\"`, `"`), nil
}

func paging(r *http.Request) (start, count int) {
	start, _ = strconv.Atoi(r.URL.Query().Get("startIndex"))
	if start < 1 {
		start = 1
	}
	count = scimMaxPer
	if v := r.URL.Query().Get("count"); v != "" {
		count, _ = strconv.Atoi(v)
	}
	if count < 0 {
		count = 0
	}
	if count > scimMaxPer {
		count = scimMaxPer
	}
	return
}

func (c *scimCtx) listResponse(total, start int, items []any) error {
	return c.json(200, map[string]any{"schemas": []string{scimList}, "totalResults": total, "startIndex": start, "itemsPerPage": len(items), "Resources": items})
}

func scimListUsers(c *scimCtx) error {
	attr, val, err := parseFilter(c.r.URL.Query().Get("filter"))
	if err != nil {
		return err
	}
	us, err := c.listUsers()
	if err != nil {
		return err
	}
	filtered := []*core.User{}
	for _, u := range us {
		switch attr {
		case "":
		case "username", "emails.value", "emails":
			if !strings.EqualFold(u.Email, val) {
				continue
			}
		case "externalid":
			if u.ExternalID == nil || *u.ExternalID != val {
				continue
			}
		case "id":
			if u.ID != val {
				continue
			}
		default:
			return &core.Error{Status: 400, Msg: "unsupported filter attribute " + attr}
		}
		filtered = append(filtered, u)
	}
	start, count := paging(c.r)
	items := []any{}
	for i := start - 1; i < len(filtered) && len(items) < count; i++ {
		items = append(items, c.userResource(filtered[i]))
	}
	return c.listResponse(len(filtered), start, items)
}

// listUsers is the directory the token sees: one workspace's members, or every
// person in the org for an instance token.
func (c *scimCtx) listUsers() ([]*core.User, error) {
	if c.inst {
		return c.s.Svc.ListOrgUsers(c.r.Context(), c.orgID)
	}
	return c.s.Svc.ListMembers(c.r.Context(), c.wsID)
}

func (c *scimCtx) member(id string) (*core.User, error) {
	u, err := c.s.Svc.GetUser(c.r.Context(), id)
	if err != nil {
		return nil, &core.Error{Status: 404, Msg: "user not found"}
	}
	if c.inst {
		if u.OrgID != c.orgID {
			return nil, &core.Error{Status: 404, Msg: "user not found"}
		}
		return u, nil
	}
	if !c.s.Svc.IsMember(c.r.Context(), c.wsID, u.ID) {
		return nil, &core.Error{Status: 404, Msg: "user not found"}
	}
	return u, nil
}

func scimCreateUser(c *scimCtx) error {
	var in scimUserIn
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	email := strings.ToLower(strings.TrimSpace(in.email()))
	if email == "" || !strings.Contains(email, "@") {
		return &core.Error{Status: 400, Msg: "userName or a primary email is required"}
	}
	org, err := c.org(ctx)
	if err != nil {
		return err
	}
	active, hasActive := scimBool(in.Active)
	deactivate := hasActive && !active
	u, err := c.s.Svc.FindUserByEmail(ctx, email)
	existing := err == nil
	if existing {
		if u.OrgID != org {
			return &core.Error{Status: 409, Msg: "user already exists"}
		}
		if !c.inst && c.s.Svc.IsMember(ctx, c.wsID, u.ID) {
			return &core.Error{Status: 409, Msg: "user already exists"}
		}
		c.s.Svc.DB.Exec(ctx, `update flutics.users set external_id = coalesce($2, external_id) where id = $1`, u.ID, in.ExternalID)
		if c.inst && !deactivate {
			// Already provisioned in the org: nothing to create, and SCIM must
			// see the same person rather than a duplicate.
			u, _ = c.s.Svc.GetUser(ctx, u.ID)
			return c.json(201, c.userResource(u))
		}
	} else {
		u, err = c.s.Svc.CreateUser(ctx, org, email, in.displayName(), "", "scim", in.ExternalID)
		if err != nil {
			return err
		}
		if c.s.Svc.Cfg.Cell.Mode {
			oid, err := tenantorg.ParseID(org)
			if err != nil {
				return err
			}
			if err := c.s.Svc.EnsureOrgMember(ctx, oid, u.ID, "member"); err != nil {
				return err
			}
		}
	}
	if deactivate {
		// Deactivate before linking, so a refused last-admin change leaves no
		// membership behind.
		if err := c.s.Svc.SetDirectoryUserStatus(ctx, u.ID, "suspended"); err != nil {
			return err
		}
	}
	if !c.inst {
		if c.s.Svc.Cfg.Cell.Mode {
			oid, err := tenantorg.ParseID(org)
			if err != nil {
				return err
			}
			if err := c.s.Svc.EnsureOrgMember(ctx, oid, u.ID, "member"); err != nil {
				return err
			}
		}
		if err := c.s.Svc.AddMember(ctx, c.wsID, u.ID, "scim"); err != nil {
			return err
		}
		c.s.Svc.SetSubjectRoles(ctx, c.wsID, "user", u.ID, []string{c.s.Svc.BuiltinRoleID(ctx, "Member")})
	}
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.user.create", email, nil)
	u, _ = c.s.Svc.GetUser(ctx, u.ID)
	return c.json(201, c.userResource(u))
}

func scimGetUser(c *scimCtx) error {
	u, err := c.member(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	return c.json(200, c.userResource(u))
}

func (c *scimCtx) applyUser(u *core.User, name, email *string, ext *string, active *bool) error {
	ctx := c.r.Context()
	db := c.s.Svc.DB
	if name != nil && strings.TrimSpace(*name) != "" {
		if _, err := db.Exec(ctx, `update flutics.users set name = $2 where id = $1`, u.ID, strings.TrimSpace(*name)); err != nil {
			return err
		}
	}
	if email != nil && strings.Contains(*email, "@") && !strings.EqualFold(*email, u.Email) {
		if _, err := db.Exec(ctx, `update flutics.users set email = lower($2) where id = $1`, u.ID, *email); err != nil {
			return &core.Error{Status: 409, Msg: "email already in use"}
		}
	}
	if ext != nil {
		db.Exec(ctx, `update flutics.users set external_id = $2 where id = $1`, u.ID, *ext)
	}
	if active != nil {
		st := "active"
		if !*active {
			st = "suspended"
		}
		if err := c.s.Svc.SetDirectoryUserStatus(ctx, u.ID, st); err != nil {
			return err
		}
		c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.user."+st, u.Email, nil)
	}
	return nil
}

func scimPutUser(c *scimCtx) error {
	u, err := c.member(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	var in scimUserIn
	if err := c.bind(&in); err != nil {
		return err
	}
	name, email := in.displayName(), in.email()
	var active *bool
	if b, ok := scimBool(in.Active); ok {
		active = &b
	}
	if err := c.applyUser(u, &name, &email, in.ExternalID, active); err != nil {
		return err
	}
	u, _ = c.s.Svc.GetUser(c.r.Context(), u.ID)
	return c.json(200, c.userResource(u))
}

type patchOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type patchReq struct {
	Operations []patchOp `json:"Operations"`
}

func (p *patchReq) UnmarshalJSON(b []byte) error {
	type raw patchReq
	var r struct {
		raw
		Ops []patchOp `json:"operations"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	p.Operations = r.Operations
	if len(p.Operations) == 0 {
		p.Operations = r.Ops
	}
	return nil
}

func rawString(v json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s, true
	}
	return "", false
}

func rawBool(v json.RawMessage) (bool, bool) {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return false, false
	}
	return scimBool(x)
}

func scimPatchUser(c *scimCtx) error {
	u, err := c.member(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	var in patchReq
	if err := c.bind(&in); err != nil {
		return err
	}
	var name, email, ext *string
	var active *bool
	given, family, _ := strings.Cut(u.Name, " ")
	nameParts := false
	set := func(path string, v json.RawMessage) {
		switch strings.ToLower(path) {
		case "active":
			if b, ok := rawBool(v); ok {
				active = &b
			}
		case "displayname", "name.formatted":
			if s, ok := rawString(v); ok {
				name = &s
			}
		case "name.givenname":
			if s, ok := rawString(v); ok {
				given, nameParts = s, true
			}
		case "name.familyname":
			if s, ok := rawString(v); ok {
				family, nameParts = s, true
			}
		case "username", `emails[type eq "work"].value`, "emails[primary eq true].value":
			if s, ok := rawString(v); ok {
				email = &s
			}
		case "externalid":
			if s, ok := rawString(v); ok {
				ext = &s
			}
		}
	}
	for _, op := range in.Operations {
		switch strings.ToLower(op.Op) {
		case "replace", "add":
			if op.Path != "" {
				set(op.Path, op.Value)
				continue
			}
			var obj map[string]json.RawMessage
			if json.Unmarshal(op.Value, &obj) != nil {
				return &core.Error{Status: 400, Msg: "invalid patch value"}
			}
			for k, v := range obj {
				if strings.EqualFold(k, "name") {
					var n scimName
					if json.Unmarshal(v, &n) == nil {
						if n.Formatted != "" {
							name = &n.Formatted
						}
						if n.GivenName != "" {
							given, nameParts = n.GivenName, true
						}
						if n.FamilyName != "" {
							family, nameParts = n.FamilyName, true
						}
					}
					continue
				}
				set(k, v)
			}
		case "remove":
			// Removing attributes is a no-op for the attributes Flutics stores.
		default:
			return &core.Error{Status: 400, Msg: "unsupported op " + op.Op}
		}
	}
	if nameParts && name == nil {
		n := strings.TrimSpace(given + " " + family)
		name = &n
	}
	if err := c.applyUser(u, name, email, ext, active); err != nil {
		return err
	}
	u, _ = c.s.Svc.GetUser(c.r.Context(), u.ID)
	return c.json(200, c.userResource(u))
}

// scimDeleteUser deprovisions: the user leaves the workspace; with no other
// memberships left they are suspended (sessions and tokens revoked). An instance
// token provisions the directory, so it deprovisions from every workspace.
func scimDeleteUser(c *scimCtx) error {
	u, err := c.member(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	if err := c.s.Svc.DeprovisionDirectoryUser(ctx, u.ID, c.scope()); err != nil {
		return err
	}
	if _, _, err := c.s.Svc.ClearIdPGroupMembership(ctx, u.ID); err != nil {
		return err
	}
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.user.delete", u.Email, nil)
	c.w.WriteHeader(204)
	return nil
}

// ---- groups ----

type scimMember struct {
	Value   string `json:"value"`
	Display string `json:"display,omitempty"`
}

type scimGroupIn struct {
	DisplayName string       `json:"displayName"`
	ExternalID  *string      `json:"externalId"`
	Members     []scimMember `json:"members"`
}

// scimGroupView is a group in either scope: a workspace's Flutics group or a
// directory group an instance token provisions.
type scimGroupView struct {
	ID         string
	Name       string
	ExternalID string
	Members    []scimMember
}

func (c *scimCtx) groupResource(g *scimGroupView, withMembers bool) map[string]any {
	r := map[string]any{"schemas": []string{scimGroup}, "id": g.ID, "displayName": g.Name,
		"meta": map[string]any{"resourceType": "Group", "location": c.base() + "/Groups/" + g.ID}}
	if g.ExternalID != "" {
		r["externalId"] = g.ExternalID
	}
	if withMembers {
		ms := []map[string]string{}
		for _, m := range g.Members {
			ms = append(ms, map[string]string{"value": m.Value, "display": m.Display, "$ref": c.base() + "/Users/" + m.Value})
		}
		r["members"] = ms
	}
	return r
}

func (c *scimCtx) listGroups() ([]*scimGroupView, error) {
	ctx := c.r.Context()
	if c.inst {
		igs, err := c.s.Svc.ListIdPGroups(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]*scimGroupView, 0, len(igs))
		for _, g := range igs {
			v := &scimGroupView{ID: g.ID, Name: g.Name, ExternalID: g.ExternalID}
			for _, id := range g.MemberIDs {
				name := ""
				if u, err := c.s.Svc.GetUser(ctx, id); err == nil {
					name = u.Name
				}
				v.Members = append(v.Members, scimMember{Value: id, Display: name})
			}
			out = append(out, v)
		}
		return out, nil
	}
	gs, err := c.s.Svc.ListGroups(ctx, c.wsID)
	if err != nil {
		return nil, err
	}
	out := make([]*scimGroupView, 0, len(gs))
	for _, g := range gs {
		v := &scimGroupView{ID: g.ID, Name: g.Name}
		if g.ExternalID != nil {
			v.ExternalID = *g.ExternalID
		}
		for _, m := range g.Members {
			v.Members = append(v.Members, scimMember{Value: m.ID, Display: m.Name})
		}
		out = append(out, v)
	}
	return out, nil
}

func (c *scimCtx) group(id string) (*scimGroupView, error) {
	gs, err := c.listGroups()
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		if g.ID == id {
			return g, nil
		}
	}
	return nil, &core.Error{Status: 404, Msg: "group not found"}
}

func scimListGroups(c *scimCtx) error {
	attr, val, err := parseFilter(c.r.URL.Query().Get("filter"))
	if err != nil {
		return err
	}
	gs, err := c.listGroups()
	if err != nil {
		return err
	}
	withMembers := !strings.Contains(strings.ToLower(c.r.URL.Query().Get("excludedAttributes")), "members")
	filtered := []*scimGroupView{}
	for _, g := range gs {
		switch attr {
		case "":
		case "displayname":
			if !strings.EqualFold(g.Name, val) {
				continue
			}
		case "externalid":
			if g.ExternalID != val {
				continue
			}
		case "id":
			if g.ID != val {
				continue
			}
		default:
			return &core.Error{Status: 400, Msg: "unsupported filter attribute " + attr}
		}
		filtered = append(filtered, g)
	}
	start, count := paging(c.r)
	items := []any{}
	for i := start - 1; i < len(filtered) && len(items) < count; i++ {
		items = append(items, c.groupResource(filtered[i], withMembers))
	}
	return c.listResponse(len(filtered), start, items)
}

func (c *scimCtx) memberIDs(ms []scimMember) ([]string, error) {
	out := []string{}
	for _, m := range ms {
		if _, err := c.member(m.Value); err != nil {
			return nil, &core.Error{Status: 400, Msg: fmt.Sprintf("member %s is not provisioned", m.Value)}
		}
		out = append(out, m.Value)
	}
	return out, nil
}

func (c *scimCtx) markSynced(groupID string) {
	if c.inst {
		return
	}
	c.s.Svc.DB.Exec(c.r.Context(), `update flutics.groups set synced_at = now(), source = 'scim' where id = $1 and source in ('local','scim')`, groupID)
}

// syncGroupMembers stores a group's membership in its own scope and applies the
// IdP rules the membership selects.
func (c *scimCtx) syncGroupMembers(g *scimGroupView, ids []string) error {
	ctx := c.r.Context()
	if c.inst {
		_, _, err := c.s.Svc.SetSCIMGroupMembers(ctx, g.Name, ids)
		if err != nil {
			return err
		}
		return c.s.Svc.MirrorIdPGroupToOrg(ctx, g.ID)
	}
	if err := c.s.Svc.SetGroupMembers(ctx, c.wsID, g.ID, ids); err != nil {
		return err
	}
	c.markSynced(g.ID)
	if _, _, err := c.s.Svc.SetSCIMGroupMembers(ctx, scimGroupKey(g), ids); err != nil {
		return err
	}
	return nil
}

// scimGroupKey is what rules match: the IdP's externalId when there is one,
// else the display name.
func scimGroupKey(g *scimGroupView) string {
	if g.ExternalID != "" {
		return g.ExternalID
	}
	return g.Name
}

func scimCreateGroup(c *scimCtx) error {
	var in scimGroupIn
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	ids, err := c.memberIDs(in.Members)
	if err != nil {
		return err
	}
	ext := ""
	if in.ExternalID != nil {
		ext = *in.ExternalID
	}
	var g *scimGroupView
	if c.inst {
		ig, err := c.s.Svc.CreateIdPGroup(ctx, in.DisplayName, ext)
		if err != nil {
			return err
		}
		_, _, err = c.s.Svc.SetSCIMGroupMembers(ctx, scimGroupKey(&scimGroupView{Name: ig.Name, ExternalID: ig.ExternalID}), ids)
		if err != nil {
			return err
		}
		if err := c.s.Svc.MirrorIdPGroupToOrg(ctx, ig.ID); err != nil {
			return err
		}
		g, _ = c.group(ig.ID)
	} else {
		mg, err := c.s.Svc.EnsureSCIMGroup(ctx, c.wsID, in.DisplayName, in.ExternalID)
		if err != nil {
			return err
		}
		if mg.ExternalID != nil {
			ext = *mg.ExternalID // a linked group keeps its existing key
		}
		g = &scimGroupView{ID: mg.ID, Name: mg.Name, ExternalID: ext}
		if err := c.syncGroupMembers(g, ids); err != nil {
			return err
		}
		g, _ = c.group(mg.ID)
	}
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.group.create", g.Name, nil)
	return c.json(201, c.groupResource(g, true))
}

func scimGetGroup(c *scimCtx) error {
	g, err := c.group(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	return c.json(200, c.groupResource(g, true))
}

func scimPutGroup(c *scimCtx) error {
	g, err := c.group(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	var in scimGroupIn
	if err := c.bind(&in); err != nil {
		return err
	}
	ids, err := c.memberIDs(in.Members)
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	if err := c.renameGroup(g, in.DisplayName); err != nil {
		return err
	}
	if err := c.syncGroupMembers(g, ids); err != nil {
		return err
	}
	g, _ = c.group(g.ID)
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.group.update", g.Name, map[string]any{"members": len(ids)})
	return c.json(200, c.groupResource(g, true))
}

func (c *scimCtx) renameGroup(g *scimGroupView, name string) error {
	if name == "" || name == g.Name {
		return nil
	}
	if c.inst {
		return c.s.Svc.RenameIdPGroup(c.r.Context(), g.ID, name)
	}
	return c.s.Svc.UpdateGroup(c.r.Context(), c.wsID, g.ID, &name, nil)
}

var memberPathRe = regexp.MustCompile(`(?i)^members\[value eq "([^"]+)"\]$`)

func scimPatchGroup(c *scimCtx) error {
	g, err := c.group(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	var in patchReq
	if err := c.bind(&in); err != nil {
		return err
	}
	ctx := c.r.Context()
	members := map[string]bool{}
	for _, m := range g.Members {
		members[m.Value] = true
	}
	parseMembers := func(v json.RawMessage) ([]string, error) {
		var ms []scimMember
		if err := json.Unmarshal(v, &ms); err != nil {
			var one scimMember
			if json.Unmarshal(v, &one) != nil {
				return nil, &core.Error{Status: 400, Msg: "invalid members value"}
			}
			ms = []scimMember{one}
		}
		return c.memberIDs(ms)
	}
	for _, op := range in.Operations {
		path := strings.ToLower(op.Path)
		switch strings.ToLower(op.Op) {
		case "add", "replace":
			switch {
			case path == "members":
				ids, err := parseMembers(op.Value)
				if err != nil {
					return err
				}
				if strings.EqualFold(op.Op, "replace") {
					members = map[string]bool{}
				}
				for _, id := range ids {
					members[id] = true
				}
			case path == "displayname":
				if s, ok := rawString(op.Value); ok {
					if err := c.renameGroup(g, s); err != nil {
						return err
					}
				}
			case path == "externalid":
				if s, ok := rawString(op.Value); ok {
					if c.inst {
						c.s.Svc.SetIdPGroupExternalID(ctx, g.ID, s)
					} else {
						c.s.Svc.DB.Exec(ctx, `update flutics.groups set external_id = $2 where id = $1`, g.ID, s)
					}
				}
			case path == "":
				var obj struct {
					DisplayName *string      `json:"displayName"`
					Members     []scimMember `json:"members"`
				}
				if json.Unmarshal(op.Value, &obj) != nil {
					return &core.Error{Status: 400, Msg: "invalid patch value"}
				}
				if obj.DisplayName != nil {
					if err := c.renameGroup(g, *obj.DisplayName); err != nil {
						return err
					}
				}
				if obj.Members != nil {
					ids, err := c.memberIDs(obj.Members)
					if err != nil {
						return err
					}
					for _, id := range ids {
						members[id] = true
					}
				}
			}
		case "remove":
			if m := memberPathRe.FindStringSubmatch(op.Path); m != nil {
				delete(members, m[1])
			} else if path == "members" {
				if len(op.Value) == 0 {
					members = map[string]bool{}
				} else {
					var ms []scimMember
					json.Unmarshal(op.Value, &ms)
					for _, x := range ms {
						delete(members, x.Value)
					}
				}
			}
		default:
			return &core.Error{Status: 400, Msg: "unsupported op " + op.Op}
		}
	}
	ids := []string{}
	for id := range members {
		ids = append(ids, id)
	}
	if err := c.syncGroupMembers(g, ids); err != nil {
		return err
	}
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.group.patch", g.Name, map[string]any{"members": len(ids)})
	g, _ = c.group(g.ID)
	return c.json(200, c.groupResource(g, true))
}

func scimDeleteGroup(c *scimCtx) error {
	g, err := c.group(c.r.PathValue("id"))
	if err != nil {
		return err
	}
	ctx := c.r.Context()
	if c.inst {
		if err := c.s.Svc.DeleteIdPGroup(ctx, g.ID); err != nil {
			return err
		}
	} else {
		if _, _, err := c.s.Svc.ClearSCIMGroup(ctx, scimGroupKey(g)); err != nil {
			return err
		}
		if err := c.s.Svc.DeleteGroup(ctx, c.wsID, g.ID); err != nil {
			return err
		}
	}
	c.s.Svc.Audit(ctx, c.wsID, "", "scim", "scim.group.delete", g.Name, nil)
	c.w.WriteHeader(204)
	return nil
}
