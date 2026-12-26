//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A home without a daemon must not lend its commands to whichever daemon answers on the port it is configured with.
func TestChosenHomeNeverReachesAnotherDaemon(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", "")
	d := startCLIDaemon(t)
	home := filepath.Join(t.TempDir(), "idle")
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ListenAddr = d.Addr() }); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "--home", home, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("--home of an idle home: %v\n%s", err, out)
	}
	t.Setenv("KAJI_HOME", home)
	if out, err := runCLI(t, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("$KAJI_HOME of an idle home: %v\n%s", err, out)
	}
	t.Setenv("KAJI_HOME", "")
	t.Setenv("PASEO_HOME", home)
	if out, err := runCLI(t, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), home) {
		t.Fatalf("$PASEO_HOME of an idle home: %v\n%s", err, out)
	}
	// A daemon that crashed leaves its record, whose process ID and port others have now.
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: d.Addr(), ServerID: "crashed"}); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "--home", home, "workspace", "ls"); err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("--home with the record of a crashed daemon: %v\n%s", err, out)
	}
}

// A command that defines its own --host hides the global one, and the daemon it names is then ignored.
func TestNoCommandHidesAGlobalFlag(t *testing.T) {
	root := newRootCmd()
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			sub.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if sub.CommandPath() == "kaji tasks list" && f.Name == "host" {
					// It filters by the name of a host and hands an address on to the global flag, which TestCLITasks checks.
					return
				}
				if g := root.PersistentFlags().Lookup(f.Name); g != nil && g != f {
					t.Errorf("%s hides the global --%s", sub.CommandPath(), f.Name)
				}
			})
			walk(sub)
		}
	}
	walk(root)
}

func TestRelativeScheduleDirectory(t *testing.T) {
	d := startCLIDaemon(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	want, err := filepath.Abs("sub")
	if err != nil {
		t.Fatal(err)
	}
	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "look around", "--every", "1h", "--provider", "claude", "--cwd", "sub")
	if sc.Cwd != want {
		t.Fatalf("cwd = %q, want %q", sc.Cwd, want)
	}
}
