package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCompletionNeedsSettledTree(t *testing.T) {
	parent := protocol.AgentSnapshot{ID: "p", WorkspaceID: "ws", Status: protocol.AgentStatusIdle, LastSequence: 4}
	child := protocol.AgentSnapshot{ID: "child", ParentAgentID: "p", WorkspaceID: "ws", Status: protocol.AgentStatusRunning}
	for _, change := range []func(*protocol.AgentSnapshot){
		func(*protocol.AgentSnapshot) {},
		func(a *protocol.AgentSnapshot) {
			a.Status = protocol.AgentStatusIdle
			a.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "p1"}}
		},
		func(a *protocol.AgentSnapshot) {
			a.Status = protocol.AgentStatusIdle
			a.PendingQuestions = []protocol.AgentQuestionRequest{{ID: "q1"}}
		},
		func(a *protocol.AgentSnapshot) {
			a.Status = protocol.AgentStatusIdle
			a.QueuedMessages = []protocol.QueuedMessage{{ID: "queued"}}
		},
	} {
		c := child
		change(&c)
		if _, ok := completionStamp("ws", []protocol.AgentSnapshot{parent, c}); ok {
			t.Fatal("completed a workspace with active descendants")
		}
	}
	agents := []protocol.AgentSnapshot{parent}
	stamp, ok := completionStamp("ws", agents)
	if !ok {
		t.Fatal("idle task rejected")
	}
	parent.LastSequence++
	next, ok := completionStamp("ws", []protocol.AgentSnapshot{parent})
	if !ok || next == stamp {
		t.Fatal("a subsequent turn did not reopen the task")
	}
}

func TestCompletionIsNotArchive(t *testing.T) {
	in := InboxInput{Workspaces: []protocol.Workspace{{ID: "a"}, {ID: "auto"}}, Agents: []protocol.AgentSnapshot{{ID: "a1", WorkspaceID: "a", Status: protocol.AgentStatusIdle}, {ID: "a2", WorkspaceID: "auto", Status: protocol.AgentStatusIdle}}, Automated: map[string]bool{"auto": true}, Completed: map[string]bool{"a": true, "auto": true}, Now: time.Now()}
	for _, sec := range BuildInbox(in) {
		if sec.Key != "inbox:"+InboxDone {
			continue
		}
		if len(sec.Workspaces) != 2 || sec.Workspaces[0].Archived || sec.Workspaces[1].Archived {
			t.Fatal("completion changed archival state")
		}
		return
	}
	t.Fatal("missing completed group")
}

func TestDecisionCannotFollowDuplicateAgentAcrossHosts(t *testing.T) {
	a := protocol.AgentSnapshot{ID: "same", WorkspaceID: "ws", PendingPermissions: []protocol.AgentPermissionRequest{{ID: "perm"}}}
	c := SlotCard{Kind: SlotPermission, Agent: a, Permission: a.PendingPermissions[0], HostID: "remote"}
	if !matchesDecision(c, []protocol.AgentSnapshot{a}) {
		t.Fatal("original request rejected")
	}
	a.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "next"}}
	if matchesDecision(c, []protocol.AgentSnapshot{a}) {
		t.Fatal("stale permission accepted")
	}
	h := dispatchHome(t, mapBackend{})
	h.app.Agents.Set([]protocol.AgentSnapshot{c.Agent})
	if h.app.ApproveCard(c, false) {
		t.Fatal("missing remote silently fell back to local")
	}
}
