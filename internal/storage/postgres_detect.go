package storage

// IsPostgres reports whether writes for this backend go to flutics.blobs.
func IsPostgres(s Storage) bool {
	if d, ok := s.(*Dynamic); ok {
		s = d.Current()
	}
	_, ok := s.(*Postgres)
	return ok
}
