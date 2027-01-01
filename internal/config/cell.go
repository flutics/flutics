package config

import (
	"errors"
	"os"
	"strings"

	"github.com/flutics/flutics/internal/orgdek"
	"golang.org/x/net/publicsuffix"
)

// Cell holds FLUTICS_* cell-mode settings (parsed once at startup).
type Cell struct {
	Mode                bool
	CellID              string
	BaseDomain          string
	ContentBaseDomain   string
	AdminTokenSHA256    string // PR2
	CPIssuer            string
	CPPublicKeysJSON    string
	CPAdminOrigin       string
	CPAdminToken        string
	CPOrgOrigin         string // control-plane /org/v1 origin (defaults to CP admin origin)
	BillingAssertionKey string // base64url ed25519 seed for cell→CP org billing JWS
	ManagedPolicy       string // FLUTICS_MANAGED_POLICY: self (default) | operator
	KEK                 orgdek.KEK
	KEKConfigured       bool
	DeletedPurge        bool // FLUTICS_CELL_DELETED_PURGE: run archived-row purge in cell mode (default off)
}

const (
	ManagedPolicySelf     = "self"
	ManagedPolicyOperator = "operator"
)

// ParseManagedPolicy normalizes FLUTICS_MANAGED_POLICY; default self.
func ParseManagedPolicy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case ManagedPolicyOperator:
		return ManagedPolicyOperator
	default:
		return ManagedPolicySelf
	}
}

func envBool(name string) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes"
}

// siteOf is the registrable domain of a host name, or the name itself when it has none.
func siteOf(domain string) string {
	d := strings.ToLower(strings.TrimSuffix(domain, "."))
	if site, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil {
		return site
	}
	return d
}

// LoadCell reads FLUTICS_* env vars. Invalid combinations fail at startup when Mode is true.
func LoadCell() (Cell, error) {
	c := Cell{
		Mode:                envBool("FLUTICS_CELL_MODE"),
		CellID:              strings.TrimSpace(os.Getenv("FLUTICS_CELL_ID")),
		BaseDomain:          strings.TrimSpace(os.Getenv("FLUTICS_CELL_BASE_DOMAIN")),
		ContentBaseDomain:   strings.TrimSpace(os.Getenv("FLUTICS_CONTENT_BASE_DOMAIN")),
		AdminTokenSHA256:    strings.TrimSpace(os.Getenv("FLUTICS_CELL_ADMIN_TOKEN_SHA256")),
		CPIssuer:            strings.TrimSpace(os.Getenv("FLUTICS_CP_ISSUER")),
		CPPublicKeysJSON:    strings.TrimSpace(os.Getenv("FLUTICS_CP_PUBLIC_KEYS")),
		CPAdminOrigin:       strings.TrimSpace(os.Getenv("FLUTICS_CP_ADMIN_ORIGIN")),
		CPAdminToken:        strings.TrimSpace(os.Getenv("FLUTICS_CP_ADMIN_TOKEN")),
		CPOrgOrigin:         strings.TrimSpace(os.Getenv("FLUTICS_CP_ORG_ORIGIN")),
		BillingAssertionKey: strings.TrimSpace(os.Getenv("FLUTICS_CELL_BILLING_ASSERTION_KEY")),
		ManagedPolicy:       ParseManagedPolicy(os.Getenv("FLUTICS_MANAGED_POLICY")),
		DeletedPurge:        envBool("FLUTICS_CELL_DELETED_PURGE"),
	}
	if c.Mode && c.BaseDomain == "" {
		return c, errors.New("FLUTICS_CELL_MODE requires FLUTICS_CELL_BASE_DOMAIN")
	}
	if c.Mode && c.ContentBaseDomain != "" {
		// App content must never share a site with the shell, or app code could reach its cookies.
		shell, content := siteOf(c.BaseDomain), siteOf(c.ContentBaseDomain)
		if strings.ContainsAny(c.ContentBaseDomain, "/:") || shell == content {
			return c, errors.New("FLUTICS_CONTENT_BASE_DOMAIN must be a bare domain on a different registrable domain from FLUTICS_CELL_BASE_DOMAIN")
		}
	}
	if c.Mode {
		kek, err := orgdek.LoadKEK()
		if err == nil {
			c.KEK = kek
			c.KEKConfigured = true
		} else if os.Getenv("FLUTICS_CELL_MASTER_KEY") != "" {
			return c, err
		}
	}
	return c, nil
}
