//go:build unix && !js

package daemoncmd

import (
	"os"
	"syscall"
)

// forwardTo replaces this process with binary, which keeps the terminal, signals and exit code as they are. It returns only when that fails.
func forwardTo(binary string, env []string) error {
	return syscall.Exec(binary, os.Args, env)
}

// trustedOwner reports whether path belongs to this user or root. A command with the home of someone else must not run a program they chose.
func trustedOwner(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == 0 || int(st.Uid) == os.Geteuid())
}
