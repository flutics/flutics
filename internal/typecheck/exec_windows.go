//go:build windows

package typecheck

import (
	"os/exec"
	"time"
)

// configureTSCmd bounds the wait after a timeout; only the direct child is killed.
func configureTSCmd(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}
