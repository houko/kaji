package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCompletionNeedsSettledTree(t *testing.T) {
	parent := protocol.SessionSnapshot{ID: "p", WorkspaceID: "ws", Status: protocol.SessionStatusIdle, LastSequence: 4}
	child := protocol.SessionSnapshot{ID: "child", ParentSessionID: "p", WorkspaceID: "ws", Status: protocol.SessionStatusRunning}
	for _, change := range []func(*protocol.SessionSnapshot){
		func(*protocol.SessionSnapshot) {},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p1"}}
		},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}}
		},
		func(a *protocol.SessionSnapshot) {
			a.Status = protocol.SessionStatusIdle
			a.QueuedMessages = []protocol.QueuedMessage{{ID: "queued"}}
		},
	} {
		c := child
		change(&c)
		if _, ok := completionStamp("ws", []protocol.SessionSnapshot{parent, c}); ok {
			t.Fatal("completed a workspace with active descendants")
		}
	}
	sessions := []protocol.SessionSnapshot{parent}
	stamp, ok := completionStamp("ws", sessions)
	if !ok {
		t.Fatal("idle task rejected")
	}
	parent.LastSequence++
	next, ok := completionStamp("ws", []protocol.SessionSnapshot{parent})
	if !ok || next == stamp {
		t.Fatal("a subsequent turn did not reopen the task")
	}
}

func TestCompletionIsNotArchive(t *testing.T) {
	in := InboxInput{Workspaces: []protocol.Workspace{{ID: "a"}, {ID: "auto"}}, Sessions: []protocol.SessionSnapshot{{ID: "a1", WorkspaceID: "a", Status: protocol.SessionStatusIdle}, {ID: "a2", WorkspaceID: "auto", Status: protocol.SessionStatusIdle}}, Automated: map[string]bool{"auto": true}, Completed: map[string]bool{"a": true, "auto": true}, Now: time.Now()}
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

func TestDecisionCannotFollowDuplicateSessionAcrossHosts(t *testing.T) {
	a := protocol.SessionSnapshot{ID: "same", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm"}}}
	c := SlotCard{Kind: SlotPermission, Session: a, Permission: a.PendingPermissions[0], HostID: "remote"}
	if !matchesDecision(c, []protocol.SessionSnapshot{a}) {
		t.Fatal("original request rejected")
	}
	a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "next"}}
	if matchesDecision(c, []protocol.SessionSnapshot{a}) {
		t.Fatal("stale permission accepted")
	}
	h := dispatchHome(t, mapBackend{})
	h.app.Sessions.Set([]protocol.SessionSnapshot{c.Session})
	if h.app.ApproveCard(c, false) {
		t.Fatal("missing remote silently fell back to local")
	}
}
