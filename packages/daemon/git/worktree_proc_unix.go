//go:build !windows && !js

package git

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// stopWithChildren makes the end of cmd's context ask git and what it started, such as a hook or an LFS download, to stop. git then removes the worktree it was adding.
func stopWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

// killChildren ends what is left of a cmd that stopWithChildren set up, so it writes nothing more.
func killChildren(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
