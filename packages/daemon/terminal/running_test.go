//go:build unix && !ios && !android

package terminal

import (
	"context"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRunningNamesTheProgramInTheForeground(t *testing.T) {
	m := NewManager(nil)
	t.Cleanup(m.CloseAll)
	start := func(profile protocol.TerminalProfile) string {
		t.Helper()
		info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &profile)
		if err != nil {
			t.Fatal(err)
		}
		return info.ID
	}
	input := func(id, text string) {
		t.Helper()
		if err := m.WriteInput(id, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	running := func(ids ...string) []protocol.RunningTerminal { return m.Running(context.Background(), ids) }

	idle := start(protocol.TerminalProfile{Shell: "/bin/sh", Args: []string{"-i"}})
	input(idle, "/bin/sleep 300 & echo in-back''ground\n")
	waitUntil(t, "the job in the background", func() bool { return strings.Contains(captureText(t, m, idle), "in-background") })
	if got := running(idle, "term-gone"); len(got) != 0 {
		t.Fatalf("a waiting shell with a job in the background counts as running: %+v", got)
	}

	busy := start(protocol.TerminalProfile{Shell: "/bin/sh", Args: []string{"-i"}})
	input(busy, "/bin/sleep 300\n")
	waitUntil(t, "the command", func() bool { return len(running(busy)) == 1 })
	if got := running(idle, busy); len(got) != 1 || got[0] != (protocol.RunningTerminal{TerminalID: busy, Name: "sleep"}) {
		t.Fatalf("Running = %+v, want sleep in %s", got, busy)
	}
	input(busy, "\x03")
	waitUntil(t, "the end of the command", func() bool { return len(running(busy)) == 0 })

	// Without a shell the terminal is the program's own.
	alone := start(protocol.TerminalProfile{Shell: "/bin/cat"})
	if got := running(alone); len(got) != 1 || got[0].Name != "cat" {
		t.Fatalf("Running = %+v, want cat", got)
	}

	script := start(protocol.TerminalProfile{Shell: "/bin/sh", Args: []string{"-c", "while :; do /bin/sleep 1; done"}})
	if got := running(script); len(got) != 1 {
		t.Fatalf("a shell with a command of its own does not count as running: %+v", got)
	}

	if err := m.Kill(alone); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the end of the terminal", func() bool { return len(running(alone)) == 0 })
}
