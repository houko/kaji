package state

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskFamilyFollowsSelectedDescendant(t *testing.T) {
	recent := time.Unix(300, 0)
	agents := []protocol.AgentSnapshot{
		{ID: "root", WorkspaceID: "main", ProviderSubagents: []protocol.ProviderSubagent{
			{ID: "survey", Status: protocol.ProviderSubagentCompleted, UpdatedAt: recent},
			{ID: "old", Dismissed: true},
		}},
		{ID: "child", WorkspaceID: "branch", ParentAgentID: "root", PendingQuestions: []protocol.AgentQuestionRequest{{ID: "q"}}, UpdatedAt: recent},
		{ID: "nested", ParentAgentID: "child", LastSequence: 3, Status: protocol.AgentStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "survey", Status: protocol.ProviderSubagentRunning}}},
		{ID: "side", ParentAgentID: "root", SideChatOf: "root"},
		{ID: "archived", ParentAgentID: "root", Archived: true},
		{ID: "other", WorkspaceID: "main"},
	}
	f := BuildTaskFamily(agents, "nested")
	if f.Main.AgentID != "root" || len(f.Working) != 3 || len(f.Completed) != 1 || !reflect.DeepEqual(f, BuildTaskFamily(agents, "root")) {
		t.Fatalf("unexpected task family: %+v", f)
	}
	if f.Working[0].Kind != AttentionQuestion || f.Working[2].AgentID != "nested" || f.Working[2].TranscriptID != "survey" || f.Completed[0].AgentID != "root" || f.Completed[0].TranscriptID != "survey" {
		t.Fatalf("lost ownership or recency: %+v", f)
	}
	agents[1].ParentAgentID = ""
	if detached := BuildTaskFamily(agents, "nested"); detached.Main.AgentID != "child" || len(detached.Completed) != 0 || len(detached.Working) != 2 {
		t.Fatalf("detached: %+v", detached)
	}
	agents[1].ParentAgentID = "nested"
	if BuildTaskFamily(agents, "nested").HasSubtasks() {
		t.Fatal("cyclic task list")
	}
}

func TestTaskFamilyKeepsUnsettledWorkVisible(t *testing.T) {
	for _, a := range []protocol.AgentSnapshot{
		{Status: protocol.AgentStatusRunning},
		{Status: protocol.AgentStatusIdle},
		{Status: protocol.AgentStatusError},
		{QueuedMessages: []protocol.QueuedMessage{{ID: "next"}}},
		{BackgroundWork: []protocol.BackgroundWorkItem{{ID: "job"}}},
		{ActiveTurnID: "turn"},
	} {
		a.ID, a.ParentAgentID = "child", "root"
		f := BuildTaskFamily([]protocol.AgentSnapshot{{ID: "root"}, a}, "root")
		if len(f.Working) != 1 || len(f.Completed) != 0 {
			t.Fatalf("unsettled child in completed: %+v", f)
		}
	}
}

func TestWorkspaceWaitsForProviderSubagent(t *testing.T) {
	agents := []protocol.AgentSnapshot{{ID: "main", WorkspaceID: "ws", Status: protocol.AgentStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{ID: "survey", Status: protocol.ProviderSubagentRunning}}}}
	if _, ok := completionStamp("ws", agents); ok || AgentAttention(agents[0]) != AttentionWorking {
		t.Fatal("idle parent hid active provider work")
	}
	agents[0].ProviderSubagents[0].Status = protocol.ProviderSubagentCompleted
	if _, ok := completionStamp("ws", agents); !ok || AgentAttention(agents[0]) != AttentionIdle {
		t.Fatal("finished provider work kept workspace busy")
	}
}
