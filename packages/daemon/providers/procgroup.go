//go:build !js

package providers

import "os/exec"

// IsolateProcessGroup starts cmd in its own process group (where the platform has them), so KillProcessGroup also stops the children it spawns.
func IsolateProcessGroup(cmd *exec.Cmd) { isolateProcessGroup(cmd) }

// KillProcessGroup kills cmd together with its process group.
func KillProcessGroup(cmd *exec.Cmd) { killProcessGroup(cmd) }
