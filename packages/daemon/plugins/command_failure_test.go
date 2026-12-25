//go:build !js

package plugins

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

func TestFailedCommandReportsItsStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell script")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr := NewManager(st)
	mgr.Configure(t.TempDir(), nil)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"kaji-plugin.yaml": "id: broken\nname: Broken\nversion: 1.0.0\ncommands:\n  - {name: broken, exec: broken.sh}\n",
		"broken.sh":        "echo no such table >&2\nexit 4\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ExecuteCommand(t.Context(), "broken", "", dir); err == nil || !strings.Contains(err.Error(), "exit status 4") || !strings.Contains(err.Error(), "no such table") {
		t.Fatalf("error = %v, want the exit code and the script's message", err)
	}
}
