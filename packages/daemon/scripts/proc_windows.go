//go:build windows

package scripts

import (
	"os"
	"os/exec"
)

func setProcessGroup(*exec.Cmd) {}

// Windows has no process groups addressable by signal; the launcher process is killed directly.
func terminateGroup(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Kill() == nil
}

func killGroup(pid int) { _ = terminateGroup(pid) }

func groupAlive(int) bool { return false }
