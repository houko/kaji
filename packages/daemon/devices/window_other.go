//go:build !windows && !js

package devices

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// detach keeps an emulator from getting the signals of the daemon's terminal.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
