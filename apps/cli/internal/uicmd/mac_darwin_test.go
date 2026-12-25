//go:build darwin && !ios

package uicmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestWindowSelection(t *testing.T) {
	wins := []window{{PID: 1, Window: 21}, {PID: 2, Window: 22}, {PID: 2, Window: 23}}
	for _, o := range []options{{}, {pid: 2}, {window: 24}, {pid: 1, window: 22}} {
		if _, err := selectWindow(wins, o); err == nil {
			t.Errorf("ambiguous or unavailable selection %+v", o)
		}
	}
	for _, o := range []options{{pid: 1}, {window: 21}, {pid: 1, window: 21}} {
		if w, err := selectWindow(wins, o); err != nil || w.Window != 21 {
			t.Fatalf("selection = %+v, %v", w, err)
		}
	}
}

func TestPanelsAreSelectedOnlyByWindow(t *testing.T) {
	wins := []window{{PID: 1, Window: 30, Panel: true}, {PID: 1, Window: 21}}
	for want, o := range map[int]options{21: {pid: 1}, 30: {window: 30}} {
		if w, err := selectWindow(wins, o); err != nil || w.Window != want {
			t.Fatalf("selection for %+v = %+v, %v", o, w, err)
		}
	}
	if _, err := selectWindow(wins[:1], options{}); err == nil {
		t.Error("a panel was taken without being named")
	}
}

func TestKeyChords(t *testing.T) {
	for _, s := range []string{"", "cmd+", "cmd++a", "cmd+no-such-key", "+a", "unknown+a"} {
		if _, err := parseChord(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if c, err := parseChord("Cmd+Shift+K"); err != nil || c.code != 40 || c.flags != (1<<20|1<<17) {
		t.Fatalf("chord = %v, %v", c, err)
	}
}

func TestLoadDesktopFrameworks(t *testing.T) {
	var a api
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
}

// Opt in with a CLI binary and a dedicated running Kaji window. The test edits only the command palette and never submits a task.
func TestDesktopPalette(t *testing.T) {
	cli := os.Getenv("KAJI_UI_TEST_CLI")
	if cli == "" {
		t.Skip("set KAJI_UI_TEST_CLI, KAJI_UI_TEST_PID and KAJI_UI_TEST_WINDOW for a live macOS test")
	}
	pid, window := os.Getenv("KAJI_UI_TEST_PID"), os.Getenv("KAJI_UI_TEST_WINDOW")
	for _, s := range []string{pid, window} {
		if n, err := strconv.Atoi(s); err != nil || n <= 0 {
			t.Fatal("the live test requires explicit positive process and window IDs")
		}
	}
	run := func(args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append([]string{"ui", "--pid", pid, "--window", window, "--json"}, args...)...)
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		if err != nil || !json.Valid(data) {
			t.Fatalf("ui %s did not return JSON, err = %v", args[0], err)
		}
		return data
	}
	run("focus")
	run("wait", "--gone", "--id", "command-center-dialog", "--timeout", "1s")
	run("key", "cmd+k")
	run("wait", "--id", "command-center-dialog")
	run("click", "--id", "scope-actions")
	run("key", "--role", "AXTextField", "cmd+a", "backspace")
	const text = "Kaji管家42"
	run("type", "--role", "AXTextField", text)
	var fields []element
	err := json.Unmarshal(run("tree", "--role", "AXTextField", "--values"), &fields)
	// Escape can clear a nonempty filter before it dismisses the palette.
	run("key", "--role", "AXTextField", "cmd+a", "backspace")
	run("key", "escape")
	run("wait", "--gone", "--id", "command-center-dialog")
	if err != nil || len(fields) != 1 || fields[0].Value != text {
		t.Fatalf("expected one field containing the test text, got %d fields, err = %v", len(fields), err)
	}
}
