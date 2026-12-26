//go:build !js

package workspace

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSubagentTranscript opens a sub-agent's own timeline, which shows its steps and its words in full and keeps them while it slides out.
func TestPhoneSubagentTranscript(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en", FontScale: 1.3}, core.Size{Width: 320, Height: 640}, loginTurn(), PhoneView)
	s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		a := all[0]
		a.ProviderSubagents = []protocol.ProviderSubagent{{ID: "sub", ParentSessionID: "a", Description: "Read the session package", Title: "Explore", Subtitle: "Haiku 4.5", Status: protocol.ProviderSubagentCompleted}}
		return []protocol.SessionSnapshot{a}
	})
	s.state.SubagentViewer().Set(state.SubagentRef{ParentSessionID: "a", SubagentID: "sub"})
	s.WaitFor("id:subagent-transcript-dialog >> text:No activity yet", 3*time.Second)

	output := strings.Repeat("line\n", 40) + "FAIL"
	s.state.SubagentTimelineSignal("a", "sub").Set([]protocol.TimelineRow{
		{SessionID: "a", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "The store is shared,\nso look there first."}},
		{SessionID: "a", Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallFailed, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./session", Description: "Run the tests", Output: output}}},
		{SessionID: "a", Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "The store keeps one token."}},
	})
	s.Settle()
	const sheet = "id:subagent-transcript-dialog >> "
	for _, want := range []string{"text:Read the session package", "text:Completed · Explore · Haiku 4.5", "text:/so look there first/", "text:Run the tests", "text:go test ./session", "text:The store keeps one token."} {
		s.WaitFor(sheet+want, 3*time.Second)
	}
	// The page of a step's output reads the conversation's own timeline, where these steps are not.
	if s.Exists(sheet+"role:button >> text:Run the tests") || s.Exists(sheet+"id:thread-step-full") {
		t.Error("a sub-agent's step opens a page")
	}

	s.Back()
	s.WaitUntil(3*time.Second, func() bool { return s.state.SubagentViewer().GetUntracked() == state.SubagentRef{} })
}
