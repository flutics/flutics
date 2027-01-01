//go:build unix

package typecheck

import (
	"os/exec"
	"syscall"
	"time"
)

// configureTSCmd makes a timeout stop npx and the node processes it starts.
func configureTSCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
}
