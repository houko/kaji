package providers

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestVersionIsNotTheWarningBesideIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX executables")
	}
	for _, c := range []struct{ name, script, want string }{
		{"a warning first", "echo 'WARNING: proceeding' >&2; echo codex-cli 0.150.0", "codex-cli 0.150.0"},
		{"only on the error output", "echo tool 1.2.3 >&2", "tool 1.2.3"},
		{"a failure that says why", "echo 'not signed in' >&2; exit 1", "not signed in"},
		{"a failure that says nothing", "exit 3", "unreadable (exit status 3)"},
	} {
		bin := filepath.Join(t.TempDir(), "agent")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := readVersion(t.Context(), bin, nil); got != c.want {
			t.Errorf("%s: read %q, want %q", c.name, got, c.want)
		}
	}
}
