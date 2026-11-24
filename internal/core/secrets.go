package core

import "github.com/flutics/flutics/internal/auth"

// Ring returns the instance encryption and signing key ring.
//
// FLUTICS_PREVIOUS_SECRET is always tried for Open (sealed blobs) and -reseal.
// JWT, SSO state, and signed file URLs accept the previous key only while
// time.Since(process start) < FLUTICS_PREVIOUS_SECRET_TTL (default 15m). That
// window is measured from Service.startedAt and restarts on every process
// start. FLUTICS_PREVIOUS_SECRET_TTL=0 disables previous-key verify entirely
// (Open/reseal still use FLUTICS_PREVIOUS_SECRET).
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
	k = k.WithPreviousTTL(s.Cfg.PreviousSecretTTL)
	return k.WithSealPrefixed(sealPrefixed)
}
