//go:build !js && !ios

package power

import (
	"os"
	"strconv"
	"syscall"
)

const assertionSupported = true

// acquireAssertion runs `caffeinate -i -w <daemon pid>`, which prevents idle sleep and exits by itself when the daemon does.
func acquireAssertion(lost func(error)) (Assertion, error) {
	return startHelper("caffeinate", []string{"-i", "-w", strconv.Itoa(os.Getpid())}, lost)
}

func helperSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
