package state

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskFamilyFollowsSelectedDescendant(t *testing.T) {
	recent := time.Unix(300, 0)
	sessions := []protocol.SessionSnapshot{
		{ID: "root", WorkspaceID: "main", ProviderSubagents: []protocol.ProviderSubagent{
			{ID: "survey", Status: protocol.ProviderSubagentCompleted, UpdatedAt: recent},
			{ID: "old", Dismissed: true},
		}},
		{ID: "child", WorkspaceID: "branch", ParentSessionID: "root", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}, UpdatedAt: recent},
		{ID: "nested", ParentSessionID: "child", LastSequence: 3, Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "survey", Status: protocol.ProviderSubagentRunning}}},
		{ID: "side", ParentSessionID: "root", SideChatOf: "root"},
		{ID: "archived", ParentSessionID: "root", Archived: true},
		{ID: "other", WorkspaceID: "main"},
	}
	f := BuildTaskFamily(sessions, "nested")
	if f.Main.SessionID != "root" || len(f.Working) != 3 || len(f.Completed) != 1 || !reflect.DeepEqual(f, BuildTaskFamily(sessions, "root")) {
		t.Fatalf("unexpected task family: %+v", f)
	}
	if f.Working[0].Kind != AttentionQuestion || f.Working[2].SessionID != "nested" || f.Working[2].TranscriptID != "survey" || f.Completed[0].SessionID != "root" || f.Completed[0].TranscriptID != "survey" {
		t.Fatalf("lost ownership or recency: %+v", f)
	}
	sessions[1].ParentSessionID = ""
	if detached := BuildTaskFamily(sessions, "nested"); detached.Main.SessionID != "child" || len(detached.Completed) != 0 || len(detached.Working) != 2 {
		t.Fatalf("detached: %+v", detached)
	}
	sessions[1].ParentSessionID = "nested"
	if BuildTaskFamily(sessions, "nested").HasSubtasks() {
		t.Fatal("cyclic task list")
	}
}

func TestTaskFamilyKeepsUnsettledWorkVisible(t *testing.T) {
	for _, a := range []protocol.SessionSnapshot{
		{Status: protocol.SessionStatusRunning},
		{Status: protocol.SessionStatusIdle},
		{Status: protocol.SessionStatusError},
		{QueuedMessages: []protocol.QueuedMessage{{ID: "next"}}},
		{BackgroundWork: []protocol.BackgroundWorkItem{{ID: "job"}}},
		{ActiveTurnID: "turn"},
	} {
		a.ID, a.ParentSessionID = "child", "root"
		f := BuildTaskFamily([]protocol.SessionSnapshot{{ID: "root"}, a}, "root")
		if len(f.Working) != 1 || len(f.Completed) != 0 {
			t.Fatalf("unsettled child in completed: %+v", f)
		}
	}
}

func TestWorkspaceWaitsForProviderSubagent(t *testing.T) {
	sessions := []protocol.SessionSnapshot{{ID: "main", WorkspaceID: "ws", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "survey", Status: protocol.ProviderSubagentRunning}}}}
	if _, ok := completionStamp("ws", sessions); ok || SessionAttention(sessions[0]) != AttentionWorking {
		t.Fatal("idle parent hid active provider work")
	}
	sessions[0].ProviderSubagents[0].Status = protocol.ProviderSubagentCompleted
	if _, ok := completionStamp("ws", sessions); !ok || SessionAttention(sessions[0]) != AttentionIdle {
		t.Fatal("finished provider work kept workspace busy")
	}
}
