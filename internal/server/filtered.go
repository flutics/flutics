package server

import (
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

type idName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func usersForCaller(c *Ctx, us []*core.User) any {
	if c.Perms.Has(rbac.UsersUpdate) {
		return us
	}
	out := make([]idName, len(us))
	for i, u := range us {
		out[i] = idName{ID: u.ID, Name: u.Name}
	}
	return out
}

func groupsForCaller(c *Ctx, gs []*core.Group) any {
	if c.Perms.Has(rbac.GroupsUpdate) {
		return gs
	}
	out := make([]idName, len(gs))
	for i, g := range gs {
		out[i] = idName{ID: g.ID, Name: g.Name}
	}
	return out
}

func rolesForCaller(c *Ctx, rs []*core.Role) any {
	if c.Perms.Has(rbac.WorkspacesUpdate) {
		return rs
	}
	out := make([]idName, len(rs))
	for i, r := range rs {
		out[i] = idName{ID: r.ID, Name: r.Name}
	}
	return out
}

func connectionsForCaller(c *Ctx, cs []*core.ConnectionInfo) any {
	if c.Perms.Has(rbac.WorkspacesUpdate) {
		return cs
	}
	out := make([]idName, len(cs))
	for i, x := range cs {
		out[i] = idName{ID: x.ID, Name: x.Name}
	}
	return out
}
