//go:build unix && !ios && !android

package agentworker

import (
	"os/exec"
	"syscall"
)

const detachSupported = true

// detach puts cmd in a session of its own, so signals to the daemon's process group and terminal do not reach it.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// killGroup kills the worker pid with the harness processes it started; detach made it the leader of its process group.
func killGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
