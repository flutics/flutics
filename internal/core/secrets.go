package core

import "github.com/meadow-platform/meadow/internal/auth"

// Ring returns the instance encryption and signing key ring.
func (s *Service) Ring() auth.KeyRing {
	return s.ring(false)
}

// RingReseal seals with the versioned blob format (-reseal).
func (s *Service) RingReseal() auth.KeyRing {
	return s.ring(true)
}

func (s *Service) ring(sealPrefixed bool) auth.KeyRing {
	k := auth.NewKeyRing(s.Cfg.Secret, s.Cfg.PreviousSecret)
	k = k.WithStartedAt(s.startedAt)
	if s.Cfg.PreviousSecretTTL > 0 {
		k = k.WithPreviousTTL(s.Cfg.PreviousSecretTTL)
	}
	return k.WithSealPrefixed(sealPrefixed)
}
