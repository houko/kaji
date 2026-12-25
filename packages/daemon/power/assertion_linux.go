//go:build !js && !android

package power

import "syscall"

const assertionSupported = true

// acquireAssertion holds a logind idle and sleep inhibitor through `systemd-inhibit ... sleep infinity`; the helper gets SIGKILL when the daemon dies, which drops the inhibitor.
func acquireAssertion(lost func(error)) (Assertion, error) {
	return startHelper("systemd-inhibit", []string{"--what=idle:sleep", "--mode=block", "--who=Kaji", "--why=Kaji sessions are running", "sleep", "infinity"}, lost)
}

func helperSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
