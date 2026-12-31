package server

import (
	"context"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/marketplace"
)

// verifyPublishMarketplace checks an optional marketplace attestation over the exact publish bytes.
func (s *Server) verifyPublishMarketplace(ctx context.Context, man, bundle []byte, signature, kid string) (bool, error) {
	signature = strings.TrimSpace(signature)
	kid = strings.TrimSpace(kid)
	if signature == "" && kid == "" {
		return false, nil
	}
	if signature == "" || kid == "" {
		return false, &core.Error{Status: 403, Msg: "marketplace_signature and marketplace_kid are required together"}
	}
	cat, err := s.marketplaceCatalog()
	if err != nil {
		return false, marketplaceUpstream(err)
	}
	sha := marketplace.CanonicalContentSHA256(man, bundle)
	b := marketplace.Bundle{Manifest: man, Bundle: bundle, SHA256: sha, Signature: signature, Kid: kid}
	if err := marketplace.VerifyBundle(ctx, cat.Keys(), b); err != nil {
		if strings.Contains(err.Error(), "marketplace keys") {
			return false, marketplaceUpstream(err)
		}
		return false, &core.Error{Status: 403, Msg: err.Error()}
	}
	return true, nil
}
