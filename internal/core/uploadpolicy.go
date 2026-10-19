package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/manifest"
)

// UploadPolicyFor resolves the effective upload policy for a runtime upload on appID.
func (s *Service) UploadPolicyFor(ctx context.Context, appID, actionRef, field string) (*manifest.FileUploadPolicy, error) {
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	m := rt.M
	if m == nil || !m.UploadsOn() {
		return nil, errf(403, "uploads are not enabled for this app")
	}
	ar, _, err := s.FileArgForApp(ctx, appID, actionRef, field)
	if err != nil {
		return nil, err
	}
	slot := m.SlotForField(actionRef, field)
	def := ""
	if m.Uploads != nil {
		def = m.Uploads.Retention
	}
	return manifest.MergeUploadPolicy(slot, ar, def)
}

// UploadAudienceOK checks whether the identity may upload under the policy.
func UploadAudienceOK(p *manifest.FileUploadPolicy, id *Identity) error {
	if p == nil {
		return errf(403, "upload not allowed")
	}
	if id == nil {
		id = AnonymousIdentity()
	}
	switch id.Kind {
	case "anonymous":
		if !p.AllowAnonymous {
			return errf(403, "anonymous uploads not allowed")
		}
		if p.RequireLinkToken && id.LinkToken == "" {
			return errf(403, "capability link required")
		}
	case "external":
		if !p.AllowExternal {
			return errf(403, "external uploads not allowed")
		}
	default:
		if strings.TrimSpace(id.Kind) == "" || id.Kind == "internal" {
			if !p.AllowInternal {
				return errf(403, "upload not allowed")
			}
		} else if !p.AllowInternal {
			return errf(403, "upload not allowed")
		}
	}
	return nil
}
