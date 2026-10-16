package core

import (
	"context"
	"strings"
)

// CheckCapabilityLink runs the manifest access.link_check query with an anonymous identity.
func (s *Service) CheckCapabilityLink(ctx context.Context, appID, queryID, linkToken string) error {
	queryID = strings.TrimSpace(queryID)
	if queryID == "" {
		return nil
	}
	linkToken = strings.TrimSpace(linkToken)
	if linkToken == "" {
		return errf(403, "capability link required")
	}
	id := AnonymousIdentity()
	id.LinkToken = linkToken
	res, err := s.RunQuery(ctx, appID, queryID, map[string]any{}, id)
	if err != nil {
		return err
	}
	if res.RowCount == 0 {
		return errf(403, "invalid or expired link")
	}
	return nil
}
