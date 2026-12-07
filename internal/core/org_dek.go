package core

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/orgdek"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) orgDEKEnabled() bool {
	return s.Cfg.Cell.Mode && s.OrgDEKs != nil
}

// EnsureOrgDEK creates a wrapped org DEK when cell mode and KEK are configured.
func (s *Service) EnsureOrgDEK(ctx context.Context, oid org.ID) error {
	if !s.orgDEKEnabled() {
		return nil
	}
	_, err := s.OrgDEKs.Ensure(ctx, oid)
	return err
}

func (s *Service) orgDEKRing(ctx context.Context, oid org.ID) (auth.KeyRing, uuid.UUID, error) {
	if !s.orgDEKEnabled() {
		return s.Ring(), uuid.Nil, nil
	}
	rec, dek, err := s.OrgDEKs.Current(ctx, oid)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := s.OrgDEKs.Ensure(ctx, oid); err != nil {
			return auth.KeyRing{}, uuid.Nil, err
		}
		rec, dek, err = s.OrgDEKs.Current(ctx, oid)
	}
	if err != nil {
		return auth.KeyRing{}, uuid.Nil, err
	}
	return auth.RawKeyRing(dek, orgdek.KeyIDUint32(rec.KeyID)), rec.KeyID, nil
}

// SealOrg encrypts plaintext for an org (org DEK in cell mode, else instance secret).
func (s *Service) SealOrg(ctx context.Context, oid org.ID, plain []byte) ([]byte, error) {
	ring, _, err := s.orgDEKRing(ctx, oid)
	if err != nil {
		return nil, err
	}
	return ring.WithSealPrefixed(true).Seal(plain)
}

// OpenOrg decrypts a sealed blob for an org; falls back to the instance key ring.
func (s *Service) OpenOrg(ctx context.Context, oid org.ID, sealed []byte) ([]byte, error) {
	ring, keyID, err := s.orgDEKRing(ctx, oid)
	if err != nil {
		return nil, err
	}
	if plain, err := ring.Open(sealed); err == nil {
		return plain, nil
	}
	// A blob sealed before a rotation names a retired DEK in its header.
	if s.orgDEKEnabled() && len(sealed) > 5 {
		kid := binary.BigEndian.Uint32(sealed[1:5])
		if dek, err := s.OrgDEKs.ByKeyID(ctx, oid, kid); err == nil {
			if plain, err := auth.RawKeyRing(dek, kid).Open(sealed); err == nil {
				return plain, nil
			}
		}
	}
	inst := s.Ring()
	if plain, err := inst.Open(sealed); err == nil {
		return plain, nil
	}
	_ = keyID
	return nil, fmt.Errorf("decrypt org secret")
}

// OrgRingReseal returns the org DEK key ring with prefixed seals for -reseal style passes.
func (s *Service) OrgRingReseal(ctx context.Context, oid org.ID) (auth.KeyRing, error) {
	ring, _, err := s.orgDEKRing(ctx, oid)
	if err != nil {
		return auth.KeyRing{}, err
	}
	return ring.WithSealPrefixed(true), nil
}

func (s *Service) sealOrgEnc(ctx context.Context, plain []byte) ([]byte, error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return s.Ring().Seal(plain)
	}
	return s.SealOrg(ctx, oid, plain)
}

func (s *Service) openOrgEnc(ctx context.Context, enc []byte) ([]byte, error) {
	oid, err := s.OrgID(ctx)
	if err != nil {
		return s.Ring().Open(enc)
	}
	return s.OpenOrg(ctx, oid, enc)
}

func (s *Service) needsOrgSeal(ctx context.Context, oid org.ID, enc []byte) bool {
	if !s.orgDEKEnabled() {
		return s.RingReseal().NeedsReseal(enc)
	}
	ring, _, err := s.orgDEKRing(ctx, oid)
	if err != nil {
		return false
	}
	return ring.NeedsReseal(enc)
}
