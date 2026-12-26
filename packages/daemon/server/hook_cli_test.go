package server

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Hosts set up as the README says run a daemon called kaji-cli and have no kaji on PATH, so their agent hooks ran nothing.
func TestHookCLI(t *testing.T) {
	empty, bin := t.TempDir(), t.TempDir()
	name := "kaji-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	onPath := filepath.Join(bin, name)
	if err := os.WriteFile(onPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "kaji-cli-linux-amd64")
	for _, tc := range []struct{ name, worker, path, want string }{
		{"the CLI that started the daemon", own, bin, own},
		{"kaji-cli on PATH", "", bin, onPath},
		{"none", "", empty, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.path)
			d := &Daemon{opts: Options{WorkerBinary: tc.worker}}
			if got := d.hookCLI(); got != tc.want {
				t.Fatalf("hookCLI = %q, want %q", got, tc.want)
			}
		})
	}
}
