package protocol

import (
	"reflect"
	"testing"
	"time"
)

func TestArenaStandings(t *testing.T) {
	results := []ArenaResult{
		{Entries: []ArenaEntry{{Provider: "claude", Model: "opus", Kept: true, Check: ArenaCheckPassed}, {Provider: "codex", Check: ArenaCheckFailed}}},
		{Entries: []ArenaEntry{{Provider: "claude", Model: "opus", Check: ArenaCheckRunning}, {Provider: "codex", Kept: true, Check: ArenaCheckPassed}}},
		{Entries: []ArenaEntry{{Provider: "claude", Model: "opus"}, {Provider: "claude", Model: "haiku", Kept: true}}},
		// Alone, an entry beat nobody.
		{Entries: []ArenaEntry{{Provider: "gemini", Kept: true}}},
	}
	want := []ArenaStanding{
		{Provider: "claude", Model: "haiku", Entered: 1, Kept: 1},
		{Provider: "codex", Entered: 2, Kept: 1, Checked: 2, Passed: 1},
		{Provider: "claude", Model: "opus", Entered: 3, Kept: 1, Checked: 1, Passed: 1},
	}
	if got := ArenaStandings(results); !reflect.DeepEqual(got, want) {
		t.Fatalf("standings\n got %+v\nwant %+v", got, want)
	}
	if got := ArenaStandings(nil); got == nil || len(got) != 0 {
		t.Fatalf("none: %#v", got)
	}
}

func TestArenaCheckEqual(t *testing.T) {
	now := time.Now()
	same := now.UTC()
	a := &ArenaCheck{Command: "make test", Status: ArenaCheckPassed, FinishedAt: &now}
	if b := (&ArenaCheck{Command: "make test", Status: ArenaCheckPassed, FinishedAt: &same}); !a.Equal(b) || !b.Equal(a) {
		t.Fatal("the same moment in another zone differs")
	}
	var none *ArenaCheck
	if a.Equal(none) || none.Equal(a) || !none.Equal(nil) || a.Equal(&ArenaCheck{Command: "make test", Status: ArenaCheckPassed}) {
		t.Fatal("a check equals none")
	}
}
