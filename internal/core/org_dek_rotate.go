package core

import (
	"context"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/orgdek"
)

// RotateOrgDEK mints a new DEK, re-seals org secrets, and retires the prior DEK (idempotent safe).
func (s *Service) RotateOrgDEK(ctx context.Context, slug org.Slug) error {
	if !s.orgDEKEnabled() {
		return errf(501, "org DEK not enabled")
	}
	sys := org.WithSystem(ctx)
	o, err := s.LookupOrgBySlug(sys, slug)
	if err != nil {
		return err
	}
	newID, err := s.OrgDEKs.InsertRotation(sys, o.ID)
	if err != nil {
		return err
	}
	if newID.String() == "" {
		return nil
	}
	_, err = s.resealOrgSecrets(org.WithContext(sys, o.ID), o.ID)
	return err
}

// RewrapOrgDEKsWithKEK re-encrypts wrapped DEK blobs after FLUTICS_CELL_MASTER_KEY rotation.
func (s *Service) RewrapOrgDEKsWithKEK(ctx context.Context) (int, error) {
	if !s.orgDEKEnabled() {
		return 0, errf(501, "org DEK not enabled")
	}
	sys := org.WithSystem(ctx)
	rows, err := s.OrgDEKs.ListWrapped(sys)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range rows {
		dek, err := orgdek.UnwrapDEK(s.OrgDEKs.KEK, rec.Wrapped)
		if err != nil {
			if !s.Cfg.Cell.KEK.HasPrevious() {
				return n, err
			}
			old := orgdek.KEK{Current: s.Cfg.Cell.KEK.Previous}
			dek, err = orgdek.UnwrapDEK(old, rec.Wrapped)
			if err != nil {
				return n, err
			}
		}
		next, err := orgdek.WrapDEK(s.OrgDEKs.KEK.Current, dek)
		if err != nil {
			return n, err
		}
		if err := s.OrgDEKs.UpdateWrapped(sys, rec.KeyID, next); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
