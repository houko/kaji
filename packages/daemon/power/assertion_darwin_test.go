//go:build !js && !ios

package power

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDisplayAssertionKeepsTheDisplayOn(t *testing.T) {
	a, err := acquireDisplayAssertion(func(err error) { t.Errorf("the assertion ended: %v", err) })
	if err != nil {
		t.Fatal(err)
	}
	pid := "pid " + strconv.Itoa(a.(*procAssertion).cmd.Process.Pid) + "("
	held := func() bool {
		out, err := exec.Command("pmset", "-g", "assertions").Output()
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(out)) {
			if strings.Contains(line, pid) && strings.Contains(line, "PreventUserIdleDisplaySleep") {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); !held(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the display may still turn off")
		}
	}
	a.Release()
	if held() {
		t.Fatal("the released assertion still keeps the display on")
	}
}

// TestAcquireAssertion takes a real sleep assertion, which macOS grants every user.
func TestAcquireAssertion(t *testing.T) {
	a, err := acquireAssertion(func(err error) { t.Errorf("lost the assertion: %v", err) })
	if err != nil {
		t.Fatal(err)
	}
	a.Release()
}
