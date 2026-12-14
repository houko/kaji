//go:build unix && !js

package daemoncmd

import (
	"os"
	"syscall"
)

// reexecDaemon replaces this process with a fresh copy of itself (same arguments, environment and log descriptors), keeping the PID a supervisor or the desktop app tracks.
func reexecDaemon(exe string) error {
	return syscall.Exec(exe, os.Args, os.Environ())
}
