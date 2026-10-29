package core

import (
	"context"
	"errors"
	"strings"
)

var errOIDCGroupClaimSkip = errors.New("oidc group claim skipped")

// SyncOIDCGroups sets the user's memberships in source=oidc groups to match IdP claims.
// Local, SCIM, and Google groups are never modified.
func (s *Service) SyncOIDCGroups(ctx context.Context, wsID, userID string, claims []string) (added, removed int, err error) {
	want := map[string]bool{}
	for _, c := range claims {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		g, err := s.findOrCreateOIDCGroup(ctx, wsID, c)
		if err != nil {
			if errors.Is(err, errOIDCGroupClaimSkip) {
				continue
			}
			return 0, 0, err
		}
		want[g.ID] = true
	}
	gs, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return 0, 0, err
	}
	have := map[string]bool{}
	for _, g := range gs {
		if g.Source != "oidc" {
			continue
		}
		for _, m := range g.Members {
			if m.ID == userID {
				have[g.ID] = true
			}
		}
	}
	for gid := range have {
		if !want[gid] {
			if err := s.RemoveGroupMember(ctx, gid, userID); err != nil {
				return added, removed, err
			}
			removed++
		}
	}
	for gid := range want {
		if have[gid] {
			continue
		}
		if err := s.AddGroupMember(ctx, wsID, gid, userID); err != nil {
			return added, removed, err
		}
		added++
	}
	return added, removed, nil
}

func (s *Service) findOrCreateOIDCGroup(ctx context.Context, wsID, claim string) (*Group, error) {
	gs, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		if g.Source != "oidc" {
			continue
		}
		if g.ExternalID != nil && *g.ExternalID == claim {
			return g, nil
		}
	}
	for _, g := range gs {
		if g.Source != "oidc" && strings.EqualFold(g.Name, claim) {
			return nil, errOIDCGroupClaimSkip
		}
	}
	ext := claim
	return s.CreateGroup(ctx, wsID, claim, "", "oidc", &ext)
}
