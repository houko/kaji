//go:build unix && !js

package daemoncmd

import (
	"os"
	"os/exec"
	"syscall"
)

// reexecDaemon replaces this process with a fresh copy of itself (same arguments, environment and log descriptors), keeping the PID a supervisor or the desktop app tracks.
func reexecDaemon(exe string) error {
	return syscall.Exec(exe, os.Args, os.Environ())
}

// clusterSupported is set where sessions and terminals run in processes that outlive the daemon, without which no daemon could take over from a busy one.
const clusterSupported = true

// ownGroup keeps Ctrl+C in the balancer's terminal from reaching the member, which the balancer stops itself.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
