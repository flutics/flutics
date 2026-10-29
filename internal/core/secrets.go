package core

import "github.com/meadow-platform/meadow/internal/auth"

// Ring returns the instance encryption and signing key ring.
func (s *Service) Ring() auth.KeyRing {
	return auth.NewKeyRing(s.Cfg.Secret, s.Cfg.PreviousSecret)
}
