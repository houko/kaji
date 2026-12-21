//go:build !js

package fixture

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func MoveGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// StartMoveDaemons starts the laptop daemon the app connects to and the build server daemon it links to.
func StartMoveDaemons(t *testing.T) (local, remote *server.Daemon) {
	t.Helper()
	start := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	return start(), start()
}
