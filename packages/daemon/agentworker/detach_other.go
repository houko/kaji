//go:build (!unix || ios || android) && !js

package agentworker

import "os/exec"

const detachSupported = false

func detach(*exec.Cmd) {}

func killGroup(int) {}
