//go:build !js

package daemoncmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/session"
)

func TestDaemonLeavesTheSessionItWasStartedFrom(t *testing.T) {
	for _, name := range append([]string{session.EnvSessionID, session.EnvSessionCwd, session.EnvWorkspaceID}, sessionEnv...) {
		t.Setenv(name, "caller")
	}
	kept := []string{"KAJI_HOME", "KAJI_CLI_PATH", "ANTHROPIC_API_KEY", "HTTPS_PROXY", "SSH_AUTH_SOCK"}
	for _, name := range kept {
		t.Setenv(name, "kept")
	}
	leaveCallerSession()
	for _, name := range append([]string{session.EnvSessionID, session.EnvSessionCwd, session.EnvWorkspaceID}, sessionEnv...) {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s is still %q", name, v)
		}
	}
	for _, name := range kept {
		if os.Getenv(name) != "kept" {
			t.Errorf("%s was dropped", name)
		}
	}
}

// The service files keep the PATH of whatever installed them, which may be no more than this.
func TestDaemonCompletesTheShortPathOfAService(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	system := filepath.FromSlash("/usr/bin")
	t.Setenv("PATH", system)
	prepareDaemonEnv()
	got := filepath.SplitList(os.Getenv("PATH"))
	if got[0] != system || !slices.Contains(got, filepath.Join(home, ".local", "bin")) {
		t.Errorf("PATH is %q", got)
	}
}
