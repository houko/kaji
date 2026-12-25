//go:build !windows && !js

package git

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// stopWithChildren makes the end of cmd's context ask git and what it started, such as a hook or an LFS download, to stop. git then removes its locks and a worktree it was adding. They get a session of their own, without the terminal the daemon may run in: from there a prompt for a password fails, while in the background of that terminal it would hang.
func stopWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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
