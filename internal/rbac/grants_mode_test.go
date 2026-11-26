package rbac

import (
	"testing"

	"github.com/flutics/flutics/internal/config"
)

func TestGrantsV2ModeRead(t *testing.T) {
	SetGrantsV2Mode(config.GrantsV2Off)
	if useAccessGrantsRead() {
		t.Fatal("off")
	}
	SetGrantsV2Mode(config.GrantsV2Read)
	if !useAccessGrantsRead() {
		t.Fatal("read")
	}
	t.Cleanup(func() { SetGrantsV2Mode("") })
}
