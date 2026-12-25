//go:build !js && !windows

package githost

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// stopWithChildren makes the end of cmd's context ask git and what it started, such as a fetch's ssh or a hook, to stop. git then removes its locks. They get a session of their own, without the terminal the daemon may run in: from there a prompt for a password or a host key fails, while in the background of that terminal it would hang.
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

// adoptChildren has nothing to do here: what cmd starts is in its session.
func adoptChildren(*exec.Cmd) (release func()) { return func() {} }

// killChildren ends what is left of a cmd that stopWithChildren set up, so it writes nothing more.
func killChildren(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
