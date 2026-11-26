package config

import "strings"

// GrantsV2Mode controls access_grants vs role_bindings (default off: role_bindings only).
const (
	GrantsV2Off       = "off"
	GrantsV2DualWrite = "dual-write"
	GrantsV2Read      = "read"
	GrantsV2Write     = "write"
)

// ParseGrantsV2 normalizes FLUTICS_GRANTS_V2 (invalid values become off).
func ParseGrantsV2(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case GrantsV2DualWrite, GrantsV2Read, GrantsV2Write:
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return GrantsV2Off
	}
}

// DualWriteAccessGrants is true when new grants are mirrored to access_grants.
func (c Config) DualWriteAccessGrants() bool {
	return c.GrantsV2 == GrantsV2DualWrite || c.GrantsV2 == GrantsV2Write
}

// ReadAccessGrants is true when rbac.Effective reads access_grants instead of role_bindings.
func (c Config) ReadAccessGrants() bool {
	return c.GrantsV2 == GrantsV2Read || c.GrantsV2 == GrantsV2Write
}

// WriteAccessGrantsOnly is true when role_bindings are no longer written (grants v2 write cutover).
func (c Config) WriteAccessGrantsOnly() bool {
	return c.GrantsV2 == GrantsV2Write
}
