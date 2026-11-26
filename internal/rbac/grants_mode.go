package rbac

import "sync/atomic"

var grantsV2Mode atomic.Value // string; empty or "off" uses role_bindings only.

// SetGrantsV2Mode sets FLUTICS_GRANTS_V2 for effective permission resolution (process-wide).
func SetGrantsV2Mode(mode string) {
	grantsV2Mode.Store(mode)
}

func grantsV2ModeString() string {
	m, _ := grantsV2Mode.Load().(string)
	return m
}

func useAccessGrantsRead() bool {
	switch grantsV2ModeString() {
	case "read", "write":
		return true
	default:
		return false
	}
}
