//go:build !js

package terminal

import (
	"strings"
	"testing"

	nsterm "github.com/nsgo-dev/nsgo/base/terminal"
)

func newTestEmulator(t *testing.T, cols, rows int) *screenEmulator {
	t.Helper()
	if err := nsterm.Load(); err != nil {
		t.Skipf("libghostty-vt unavailable here: %v", err)
	}
	e := newScreenEmulator(cols, rows, nil)
	if e == nil {
		t.Fatal("newScreenEmulator returned nil although libghostty-vt loads")
	}
	t.Cleanup(e.Close)
	return e
}

func TestScreenEmulatorLinesAndSnapshot(t *testing.T) {
	e := newTestEmulator(t, 40, 6)
	e.Feed([]byte("\x1b[32mhello\x1b[0m\r\nworld\r\n"))
	if got := strings.Join(e.Lines(false), "|"); got != "hello|world" {
		t.Fatalf("plain lines = %q", got)
	}
	ansi := strings.Join(e.Lines(true), "|")
	if !strings.Contains(ansi, "\x1b[") || stripANSI(ansi) != "hello|world" {
		t.Fatalf("ansi lines = %q", ansi)
	}

	// A fresh emulator fed the snapshot shows the same screen.
	snap := e.Snapshot()
	if len(snap) == 0 {
		t.Fatal("empty snapshot")
	}
	other := newTestEmulator(t, 40, 6)
	other.Feed(snap)
	if got := strings.Join(other.Lines(false), "|"); got != "hello|world" {
		t.Fatalf("restored lines = %q", got)
	}
}

func TestScreenEmulatorRestoresFullScreenProgramPastScrollbackBound(t *testing.T) {
	e := newTestEmulator(t, 30, 5)
	// More output than the raw replay buffer keeps, then a full-screen program draws on the alternate screen.
	line := strings.Repeat("x", 29) + "\r\n"
	e.Feed([]byte(strings.Repeat(line, maxScrollbackBytes/len(line)+100)))
	e.Feed([]byte("\x1b[?1049h\x1b[2J\x1b[H\x1b[1mEDITOR\x1b[0m\x1b[3;1Hstatus line"))

	other := newTestEmulator(t, 30, 5)
	other.Feed(e.Snapshot())
	text := strings.Join(other.Lines(false), "\n")
	if !strings.Contains(text, "EDITOR") || !strings.Contains(text, "status line") {
		t.Fatalf("the alternate screen is restored, got:\n%s", text)
	}
}
