//go:build !js && !windows

package githost

import (
	"os/exec"
	"syscall"
)

// ownGroup starts cmd in its own process group and stops the whole group with it, so that a fetch's ssh or a hook does not outlive a cancelled git. Git is asked to end first: it then removes its lock files.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}

// killGroup ends what a cancelled command left running.
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
