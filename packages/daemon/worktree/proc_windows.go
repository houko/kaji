//go:build windows && !js

package worktree

import "os/exec"

// configureProcessGroup keeps exec's default cancellation, which kills the shell process.
func configureProcessGroup(cmd *exec.Cmd) {}
