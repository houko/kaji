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
