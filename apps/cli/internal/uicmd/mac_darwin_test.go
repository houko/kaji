//go:build darwin && !ios

package uicmd

import (
	"testing"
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
