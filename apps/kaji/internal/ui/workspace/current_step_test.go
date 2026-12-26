package workspace

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The step a session is at stands in the title of its group and in its own row, and nothing turns while the session waits for the user.
func TestTheCurrentStepIsNotSaidAgain(t *testing.T) {
	s := startReading(t)
	call := func(seq int64, command string, status protocol.ToolCallStatus) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "a", Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", CallID: command, ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command}}}
	}
	prompt := protocol.TimelineRow{SessionID: "a", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Prepare the release"}}
	const step = transcript + " >> text:Bash · go test ./internal/api"
	show := func(display chatview.Display, asks bool, rows ...protocol.TimelineRow) {
		t.Helper()
		s.Post(func() {
			_ = s.state.Chat.Display.Set(string(display))
			ag := protocol.SessionSnapshot{ID: "a", Status: protocol.SessionStatusRunning}
			if asks {
				ag.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p", SessionID: "a", ToolName: "Bash", CreatedAt: time.Now()}}
			}
			s.state.Sessions.Set([]protocol.SessionSnapshot{ag})
			s.state.TimelineSignal("a").Set(rows)
			s.state.SelectedSessionID.Set("a")
		})
		s.Settle()
	}
	said := func(when string, want int) {
		t.Helper()
		if got := len(s.Query(step)); got != want {
			t.Errorf("%s the step is said %d times, want %d", when, got, want)
		}
	}
	spins := func(when string, want bool) {
		t.Helper()
		if got := s.Exists(transcript + " >> id:tool-group >> role:progressbar"); got != want {
			t.Errorf("%s the title of the steps turns: %v, want %v", when, got, want)
		}
	}
	first, second := call(2, "go vet ./...", protocol.ToolCallCompleted), call(3, "go test ./internal/api", protocol.ToolCallRunning)

	show(chatview.DisplayCollapseTurns, false, prompt, first, second)
	said("in a group", 1)
	spins("during a step", true)
	if !s.Exists(transcript + " >> text:Running") {
		t.Error("the last line does not say that the session works")
	}
	show(chatview.DisplayCollapseTurns, true, prompt, first, second)
	spins("while the session asks", false)
	show(chatview.DisplayCollapseTurns, false, prompt, first, second)
	spins("once it was answered", true)

	// A step that still runs after the session went on is in no title on show, so the last line names it.
	reply := protocol.TimelineRow{SessionID: "a", Sequence: 4, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "The tests run on."}}
	show(chatview.DisplayCollapseTurns, false, prompt, first, second, reply, call(5, "git status", protocol.ToolCallCompleted), call(6, "git log -1", protocol.ToolCallCompleted))
	said("in an earlier group", 1)

	// Without a group the last line is what names the step.
	show(chatview.DisplayCollapseTurns, false, prompt, second)
	said("on its own", 1)
	show(chatview.DisplayFull, false, prompt, first, second)
	said("with every row shown", 1)
}
