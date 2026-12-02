//go:build !js && !windows

package scripts

import (
	"errors"
	"os/exec"
	"syscall"
)

// setProcessGroup starts the script in its own process group so Stop can signal the whole tree (dev servers spawned by `sh -c`, npm, etc.).
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalGroup sends sig to every process in the group led by pid; it reports false once the group no longer exists.
func signalGroup(pid int, sig syscall.Signal) bool {
	if pid <= 1 {
		return false
	}
	err := syscall.Kill(-pid, sig)
	return err == nil || !errors.Is(err, syscall.ESRCH)
}

func terminateGroup(pid int) bool { return signalGroup(pid, syscall.SIGTERM) }

func killGroup(pid int) { signalGroup(pid, syscall.SIGKILL) }

func groupAlive(pid int) bool { return signalGroup(pid, 0) }
