//go:build !js

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// The CLI made ws://ssh://…/ws of an ssh:// address, so no command reached the host.
func TestHostOverSSH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	if _, err := exec.LookPath("nc"); err != nil {
		t.Skip("nc not installed")
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	_, port, _ := strings.Cut(d.Addr(), ":")

	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\nexec nc 127.0.0.1 " + port + "\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KAJI_HOME", "")

	host := "ssh://dev@build-box:2222?daemonPort=7000"
	if out, err := runCLI(t, "--host", host, "ls"); err != nil {
		t.Fatalf("--host %s: %v\n%s", host, err, out)
	}
	t.Setenv("KAJI_HOST", host)
	if out, err := runCLI(t, "ls"); err != nil {
		t.Fatalf("KAJI_HOST=%s: %v\n%s", host, err, out)
	}
	got, _ := os.ReadFile(calls)
	if n := strings.Count(string(got), "-p 2222 -W 127.0.0.1:7000 dev@build-box"); n != 2 {
		t.Fatalf("ssh ran as:\n%s", got)
	}
}
