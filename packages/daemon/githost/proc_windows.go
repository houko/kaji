//go:build windows

package githost

import (
	"os/exec"
	"syscall"
)

// ownGroup keeps a console window from appearing; exec kills the process itself when it is cancelled.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func killGroup(*exec.Cmd) {}
