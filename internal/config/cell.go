package config

import (
	"errors"
	"os"
	"strings"
)

// Cell holds FLUTICS_* cell-mode settings (parsed once at startup).
type Cell struct {
	Mode              bool
	CellID            string
	BaseDomain        string
	ContentBaseDomain string
	AdminTokenSHA256  string // PR2
	CPIssuer          string
	CPPublicKeysJSON  string
	CPAdminOrigin     string
	CPAdminToken      string
}

func envBool(name string) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes"
}

// LoadCell reads FLUTICS_* env vars. Invalid combinations fail at startup when Mode is true.
func LoadCell() (Cell, error) {
	c := Cell{
		Mode:              envBool("FLUTICS_CELL_MODE"),
		CellID:            strings.TrimSpace(os.Getenv("FLUTICS_CELL_ID")),
		BaseDomain:        strings.TrimSpace(os.Getenv("FLUTICS_CELL_BASE_DOMAIN")),
		ContentBaseDomain: strings.TrimSpace(os.Getenv("FLUTICS_CONTENT_BASE_DOMAIN")),
		AdminTokenSHA256:  strings.TrimSpace(os.Getenv("FLUTICS_CELL_ADMIN_TOKEN_SHA256")),
		CPIssuer:          strings.TrimSpace(os.Getenv("FLUTICS_CP_ISSUER")),
		CPPublicKeysJSON:  strings.TrimSpace(os.Getenv("FLUTICS_CP_PUBLIC_KEYS")),
		CPAdminOrigin:     strings.TrimSpace(os.Getenv("FLUTICS_CP_ADMIN_ORIGIN")),
		CPAdminToken:      strings.TrimSpace(os.Getenv("FLUTICS_CP_ADMIN_TOKEN")),
	}
	if c.Mode && c.BaseDomain == "" {
		return c, errors.New("FLUTICS_CELL_MODE requires FLUTICS_CELL_BASE_DOMAIN")
	}
	return c, nil
}
