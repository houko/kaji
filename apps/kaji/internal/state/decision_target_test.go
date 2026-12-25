package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDenialThatDoesNotReachTheHostKeepsItsReason(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.ConnStatus = core.NewSignal(s.Scope, "disconnected")
	ag := protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", SessionID: "se-1"}}}
	s.Sessions.Set([]protocol.SessionSnapshot{ag, {ID: "se-2", WorkspaceID: "ws-1"}})
	card := SlotCard{Kind: SlotPermission, Session: ag, Permission: ag.PendingPermissions[0]}

	if s.DecidePermission(card, protocol.PermissionDeny, "Not on main") {
		t.Fatal("a host that is away took an answer")
	}

	s.ConnStatus.Set("connected")
	key := s.Chat.SessionDraftKey("se-1")
	if !s.DecidePermission(card, protocol.PermissionDeny, "Not on main") {
		t.Fatal("the denial was not sent")
	}
	var req protocol.PermissionResponseRequest
	sent := d.next(t, &req)
	if sent.Type != protocol.MsgPermissionRespReq || req.Message != "Not on main" {
		t.Fatalf("sent %s %+v", sent.Type, req)
	}
	// The reason belongs to the session it was written for, wherever the user is by now.
	s.SelectedSessionID.Set("se-2")
	s.ActiveHostID.Set("other")
	d.answer(sent, protocol.SessionSnapshot{}, "no answer")
	q.drainUntil(t, "the reason", func() bool { return s.Chat.Draft(key).Text == "Not on main" })
	if got := s.ComposerDraft.GetUntracked(); got != "" {
		t.Fatalf("another conversation got %q", got)
	}
}
