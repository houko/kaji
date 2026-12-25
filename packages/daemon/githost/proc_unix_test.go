//go:build !js && !windows

package githost

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCommandHasNoTerminal checks that what git runs is in a session of its own: from the terminal of a daemon in the foreground, an ssh with a question would be stopped in the background instead of failing.
func TestCommandHasNoTerminal(t *testing.T) {
	f := newFixture(t)
	started, release := f.wait(t, "pre-commit")
	done := make(chan error, 1)
	go func() {
		_, _, _, err := f.run(protocol.GitHostRunRequest{Args: []string{"commit", "--allow-empty", "-m", "x"}})
		done <- err
	}()
	started()
	data, err := os.ReadFile(filepath.Join(f.base, "started"))
	if err != nil {
		t.Fatal(err)
	}
	hook, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	own, err := unix.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	if session, err := unix.Getsid(hook); err != nil || session == own {
		t.Fatalf("the hook is in session %d of the daemon's %d, %v", session, own, err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
