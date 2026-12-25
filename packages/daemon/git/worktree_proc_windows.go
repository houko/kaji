//go:build windows && !js

package git

import "os/exec"

// stopWithChildren keeps exec's default cancellation, which kills git.
func stopWithChildren(*exec.Cmd) {}

func killChildren(*exec.Cmd) {}
