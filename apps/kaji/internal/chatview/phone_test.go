package chatview

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func phoneKeys(entries []PhoneEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Key
	}
	return out
}

func TestPhoneTurnsFoldFinishedWork(t *testing.T) {
	rows := append(demoTurn(1, protocol.ToolCallCompleted), user(20, "next"), reply(21, "sure"))
	rows[7].Item.TurnDiff = &protocol.TurnDiffStat{Files: 2}
	got := PhoneTurns(rows, false, false, nil)
	if want := []string{"r:1", "w:1", "r:8", "f:1", "r:20", "r:21"}; !slices.Equal(phoneKeys(got), want) {
		t.Fatalf("keys %v, want %v", phoneKeys(got), want)
	}
	if n := len(got[1].Steps); n != 6 {
		t.Fatalf("%d steps, want 6", n)
	}
}

func TestPhoneTurnsKeepLiveWorkLast(t *testing.T) {
	rows := []protocol.TimelineRow{user(1, "go"), reply(2, "First I look."), tool(3, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallRunning)}
	got := PhoneTurns(rows, true, true, nil)
	if want := []string{"r:1", "r:2", "w:1"}; !slices.Equal(phoneKeys(got), want) || !got[2].Live {
		t.Fatalf("live: %v live=%v", phoneKeys(got), got[len(got)-1].Live)
	}
	rows = append(rows, reply(4, "Done."))
	if got := PhoneTurns(rows, false, false, nil); !slices.Equal(phoneKeys(got), []string{"r:1", "w:1", "r:4"}) || len(got[1].Steps) != 2 || got[1].Live {
		t.Fatalf("folded: %+v", got)
	}
	if got := PhoneTurns(rows, false, false, func(int64) bool { return true }); !slices.Equal(phoneKeys(got), []string{"r:1", "r:2", "r:4", "w:1"}) {
		t.Fatalf("unfolded: %v", phoneKeys(got))
	}
	if got := PhoneTurns([]protocol.TimelineRow{user(1, "go")}, true, true, nil); !slices.Equal(phoneKeys(got), []string{"r:1", "w:1"}) {
		t.Fatalf("a turn without steps yet: %v", phoneKeys(got))
	}
	if got := PhoneTurns([]protocol.TimelineRow{user(1, "go")}, true, false, nil); !slices.Equal(phoneKeys(got), []string{"r:1"}) {
		t.Fatalf("a turn that waits before its first step: %v", phoneKeys(got))
	}
}

func TestPhoneTurnsShowThatFailedChecksAreNoLongerReported(t *testing.T) {
	stopped := tool(4, "checks_given_up", protocol.ToolDetailSubAgent, "", protocol.ToolCallCompleted)
	rows := []protocol.TimelineRow{user(1, "go"), tool(2, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallCompleted), reply(3, "Done."), stopped}
	if got := PhoneTurns(rows, false, false, nil); !slices.Equal(phoneKeys(got), []string{"r:1", "w:1", "r:3", "r:4"}) || len(got[1].Steps) != 1 {
		t.Fatalf("keys %v", phoneKeys(got))
	}
}

func TestPhoneTurnsSayWhenTheConversationWentOn(t *testing.T) {
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	rows := []protocol.TimelineRow{user(1, "a"), reply(2, "b"), user(3, "c"), user(4, "d")}
	for i, at := range []time.Duration{0, time.Minute, 5 * time.Minute, 3 * time.Hour} {
		rows[i].Timestamp = start.Add(at)
	}
	got := PhoneTurns(rows, false, false, nil)
	if want := []string{"at:1", "r:1", "r:2", "r:3", "at:4", "r:4"}; !slices.Equal(phoneKeys(got), want) {
		t.Fatalf("keys %v, want %v", phoneKeys(got), want)
	}
}

func TestSteps(t *testing.T) {
	rows := []protocol.TimelineRow{
		todo(1),
		tool(2, "Read", protocol.ToolDetailRead, "a.go", protocol.ToolCallCompleted),
		tool(3, "Read", protocol.ToolDetailRead, "b.go", protocol.ToolCallCompleted),
		tool(4, "Bash", protocol.ToolDetailShell, "", protocol.ToolCallFailed),
		todo(5),
	}
	got := Steps(rows)
	if len(got) != 3 || got[0].Row().Sequence != 5 || got[0].Key != "r:1" || len(got[1].Rows) != 2 || !got[2].Failed() || got[1].Failed() {
		t.Fatalf("steps: %+v", got)
	}
	if _, ok := CurrentCall(rows); ok {
		t.Fatal("nothing runs")
	}
}

func TestLineDelta(t *testing.T) {
	for _, c := range []struct {
		before, after  string
		added, removed int
	}{
		{"a\nb\nc", "a\nx\ny\nc", 2, 1},
		{"", "a\nb\n", 2, 0},
		{"a\n", "", 0, 1},
		{"same", "same", 0, 0},
	} {
		if added, removed := LineDelta(c.before, c.after); added != c.added || removed != c.removed {
			t.Errorf("%q -> %q: +%d -%d, want +%d -%d", c.before, c.after, added, removed, c.added, c.removed)
		}
	}
}
