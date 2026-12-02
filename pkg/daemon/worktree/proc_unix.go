//go:build !windows && !js

package worktree

import (
	"os/exec"
	"syscall"
)

// configureProcessGroup runs the shell in its own process group so cancellation also stops the commands it spawned (npm, docker compose, ...).
func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
