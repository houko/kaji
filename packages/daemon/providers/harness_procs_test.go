//go:build !js

package providers

import (
	"os"
	"os/exec"
	"testing"
)

func TestHarnessProcessUntrackedAfterWait(t *testing.T) {
	// The test binary with no matching test exits at once on every platform.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	trackHarness(cmd, "agent-1")
	tracked := func() bool {
		for _, hp := range HarnessProcesses() {
			if hp.PID == pid {
				return true
			}
		}
		return false
	}
	if !tracked() {
		t.Fatal("a started harness must be tracked")
	}
	_ = cmd.Wait()
	untrackHarness(cmd)
	if tracked() {
		t.Fatal("a harness the provider waited for must not stay tracked")
	}
}
