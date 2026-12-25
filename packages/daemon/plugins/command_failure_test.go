//go:build !js

package plugins

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

// shellPlugin installs a plugin with one command, which runs script.
func shellPlugin(t *testing.T, script string) (*Manager, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell script")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"kaji-plugin.yaml": "id: broken\nname: Broken\nversion: 1.0.0\ncommands:\n  - {name: broken, exec: broken.sh}\n",
		"broken.sh":        script,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	return mgr, dir
}

func TestFailedCommandReportsItsOutput(t *testing.T) {
	mgr, dir := shellPlugin(t, "echo no such table >&2\necho 3 of 5 done\nexit 4\n")
	_, err := mgr.ExecuteCommand(t.Context(), "broken", "", dir)
	for _, want := range []string{"exit status 4", "no such table", "3 of 5 done"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q in it", err, want)
		}
	}
}

func TestCommandStoppedAtItsTimeLimit(t *testing.T) {
	mgr, dir := shellPlugin(t, "exec sleep 60\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := mgr.ExecuteCommand(ctx, "broken", "", dir); err == nil || !strings.Contains(err.Error(), "time limit of 1s") {
		t.Fatalf("error = %v, want the time limit", err)
	}
}

func TestCallingADisabledPluginSaysSo(t *testing.T) {
	mgr, _ := shellPlugin(t, "exit 0\n")
	for _, tc := range []struct {
		enabled bool
		id      string
		want    string
	}{{true, "broken", "unknown method"}, {false, "broken", "disabled"}, {true, "nosuch", "not found"}} {
		if _, err := mgr.SetEnabled("broken", tc.enabled); err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.InvokeContext(t.Context(), tc.id, "greet", nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("calling %s while enabled is %v: %v, want %q", tc.id, tc.enabled, err, tc.want)
		}
	}
}
