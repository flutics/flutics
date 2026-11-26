package server

import (
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func orgGroupsForCaller(c *Ctx, gs []*core.OrgGroup) []*core.OrgGroup {
	if c.Perms.Has(rbac.GroupsUpdate) {
		return gs
	}
	out := make([]*core.OrgGroup, len(gs))
	for i, g := range gs {
		cp := *g
		cp.Members = nil
		out[i] = &cp
	}
	return out
}

func (s *Server) listOrgGroups(c *Ctx) error {
	gs, err := s.Svc.ListOrgGroups(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(orgGroupsForCaller(c, gs))
}

func (s *Server) createOrgGroup(c *Ctx) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Members     []string `json:"members"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	ctx := c.R.Context()
	g, err := s.Svc.CreateOrgGroup(ctx, in.Name, in.Description)
	if err != nil {
		return err
	}
	if len(in.Members) > 0 {
		if err := s.Svc.SetOrgGroupMembers(ctx, g.ID, in.Members); err != nil {
			return err
		}
	}
	g, _ = s.Svc.GetOrgGroup(ctx, g.ID)
	return c.JSON(201, g)
}

func (s *Server) updateOrgGroup(c *Ctx) error {
	var in struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	id := c.Param("id")
	if err := s.Svc.UpdateOrgGroup(c.R.Context(), id, in.Name, in.Description); err != nil {
		return err
	}
	g, err := s.Svc.GetOrgGroup(c.R.Context(), id)
	if err != nil {
		return err
	}
	return c.OK(g)
}

func (s *Server) setOrgGroupMembers(c *Ctx) error {
	var in struct {
		Members []string `json:"members"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	id := c.Param("id")
	if err := s.Svc.SetOrgGroupMembers(c.R.Context(), id, in.Members); err != nil {
		return err
	}
	g, err := s.Svc.GetOrgGroup(c.R.Context(), id)
	if err != nil {
		return err
	}
	return c.OK(g)
}

func (s *Server) deleteOrgGroup(c *Ctx) error {
	if err := s.Svc.DeleteOrgGroup(c.R.Context(), c.Param("id")); err != nil {
		return err
	}
	c.W.WriteHeader(204)
	return nil
}
