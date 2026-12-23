//go:build !windows && !js

package server

import "os/exec"

func hideWorkerWindow(*exec.Cmd) {}
