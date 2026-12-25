//go:build windows

package daemoncmd

import (
	"os"
	"os/exec"
)

// reexecDaemon starts a fresh copy of this process with the same arguments and output, and lets this one exit: Windows cannot replace a running image.
func reexecDaemon(exe string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

const clusterSupported = false

func ownGroup(*exec.Cmd) {}
