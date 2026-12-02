//go:build ((!unix && !windows) || ios || android) && !js

package terminal

import "errors"

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (*ptyProcess, error) {
	return nil, errors.New("local PTY is not supported on this platform")
}

// resolveDefaultShell is empty where no local PTY runs.
func resolveDefaultShell() string { return "" }
