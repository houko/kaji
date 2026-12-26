//go:build !js

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// Bare kaji is the first thing a new user types. The test binary's output is a pipe, so this is what scripts see.
func TestBareKajiWithoutADaemon(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	home := filepath.Join(t.TempDir(), "home")
	out, err := runCLI(t, "--home", home)
	if err != nil || !strings.Contains(out, "kaji daemon start") || strings.Contains(out, "\x1b") {
		t.Fatalf("kaji = %q, %v", out, err)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("kaji created the home: %v", err)
	}
}

func TestBareKajiGivesUpOnADaemonThatIsStuck(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := mgr.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	// The system accepts the connection, but nobody ever answers it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: ln.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := runCLI(t, "--home", home)
	if err != nil || !strings.Contains(out, "does not answer") {
		t.Fatalf("kaji = %q, %v", out, err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("kaji took %s", took)
	}
}

func TestBareKajiShowsTheHosts(t *testing.T) {
	d := startCLIDaemon(t)
	out, err := runCLI(t, "--host", d.Addr())
	if err != nil || !strings.Contains(out, "running at "+d.Addr()) || !strings.Contains(out, "1 online") || !strings.Contains(out, "Providers") || strings.Contains(out, "no answer yet") {
		t.Fatalf("kaji = %q, %v", out, err)
	}
}

func TestVersionFlags(t *testing.T) {
	want := daemoncmd.VersionLine() + "\n"
	for _, flag := range []string{"--version", "-v"} {
		if out, err := runCLI(t, flag); err != nil || out != want {
			t.Errorf("kaji %s = %q, %v, want %q", flag, out, err, want)
		}
	}
}
