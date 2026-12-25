//go:build !windows && !js

package devices

import "os/exec"

func hideWindow(*exec.Cmd) {}
