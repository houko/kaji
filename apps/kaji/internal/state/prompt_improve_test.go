package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startImprover(t *testing.T) (*nsgotest.App, *AppState, *surfaceDaemon) {
	t.Helper()
	app, s, d := startSurfaceApp(t)
	s.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{ImprovePrompts: true}, Access: &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}})
	s.SelectedWorkspaceID.Set("a")
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	return app, s, d
}

func improvement(s *AppState) PromptImprovement {
	return core.Untracked(s.Scope, func() PromptImprovement { return s.Improver.State(ChatPaneMain) })
}

func TestImproveAPromptAndUndoIt(t *testing.T) {
	app, s, d := startImprover(t)
	shot := protocol.SessionAttachment{Type: "image", Name: "shot.png", Data: "AA=="}
	s.PendingAttachments.Set([]protocol.SessionAttachment{shot})
	s.Improver.Improve()
	if improvement(s) != PromptAsWritten || d.times(protocol.MsgMetadataImprovePromptReq) != 0 {
		t.Error("a composer without words asked the model")
	}
	s.ComposerDraft.Set("pls fix the sender")
	app.Settle()
	s.Improver.Improve()
	if improvement(s) != PromptImproving || s.ComposerDraft.GetUntracked() != "pls fix the sender" {
		t.Error("the draft does not stay while the model writes")
	}
	app.WaitUntil(5*time.Second, func() bool { return improvement(s) == PromptImproved })
	if got := s.ComposerDraft.GetUntracked(); got != "fix the sender" || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatalf("the composer holds %q with %d attachments", got, len(s.PendingAttachments.GetUntracked()))
	}
	s.Improver.Leave(ChatPaneMain)
	app.Settle()
	if got := s.ComposerDraft.GetUntracked(); got != "pls fix the sender" || improvement(s) != PromptAsWritten || len(s.PendingAttachments.GetUntracked()) != 1 {
		t.Fatalf("undo gave %q", got)
	}

	// Once the user changes the new wording, going back would lose that change.
	s.Improver.Improve()
	app.WaitUntil(5*time.Second, func() bool { return improvement(s) == PromptImproved })
	s.ComposerDraft.Set("fix the sender today")
	app.Settle()
	s.ComposerDraft.Set("fix the sender")
	app.Settle()
	if improvement(s) != PromptAsWritten {
		t.Error("a changed prompt can still be undone")
	}
}

func TestTypingWinsOverTheImprovedPrompt(t *testing.T) {
	app, s, d := startImprover(t)
	release := d.hold(protocol.MsgMetadataImprovePromptReq)
	s.ComposerDraft.Set("pls fix the sender")
	app.Settle()
	s.Improver.Improve()
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgMetadataImprovePromptReq) == 1 })
	s.ComposerDraft.Set("pls fix the sender and")
	app.Settle()
	if improvement(s) != PromptAsWritten {
		t.Error("the model still writes for a draft that changed")
	}
	// Back at the same words, the answer stays unwanted.
	s.ComposerDraft.Set("pls fix the sender")
	app.Settle()
	release()
	settleAnswers(app)
	if got := s.ComposerDraft.GetUntracked(); got != "pls fix the sender" {
		t.Errorf("the answer replaced the draft with %q", got)
	}

	// Stopped, it leaves the draft too.
	release = d.hold(protocol.MsgMetadataImprovePromptReq)
	s.Improver.Improve()
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgMetadataImprovePromptReq) == 2 })
	s.Improver.Leave(ChatPaneMain)
	release()
	settleAnswers(app)
	if got := s.ComposerDraft.GetUntracked(); got != "pls fix the sender" || improvement(s) != PromptAsWritten {
		t.Errorf("a stopped improvement left %q", got)
	}
}

// The answer goes into the draft it was asked for, also when another session is on screen by then.
func TestImprovedPromptGoesToItsOwnSession(t *testing.T) {
	app, s, d := startImprover(t)
	s.Sessions.Set(append(s.Sessions.GetUntracked(), protocol.SessionSnapshot{ID: "session-b", WorkspaceID: "a", Status: protocol.SessionStatusIdle}))
	release := d.hold(protocol.MsgMetadataImprovePromptReq)
	s.ComposerDraft.Set("pls fix the sender")
	app.Settle()
	s.Improver.Improve()
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgMetadataImprovePromptReq) == 1 })
	s.SelectedSessionID.Set("session-b")
	app.Settle()
	s.ComposerDraft.Set("another task")
	app.Settle()
	if improvement(s) != PromptAsWritten {
		t.Error("another session shows the improvement")
	}
	release()
	own := s.Chat.SessionDraftKey("session-a")
	app.WaitUntil(5*time.Second, func() bool { return s.Chat.Draft(own).Text == "fix the sender" })
	if got := s.ComposerDraft.GetUntracked(); got != "another task" {
		t.Errorf("the session on screen got %q", got)
	}
	s.SelectedSessionID.Set("session-a")
	app.Settle()
	if improvement(s) != PromptImproved || s.ComposerDraft.GetUntracked() != "fix the sender" {
		t.Errorf("back at the session, its composer holds %q", s.ComposerDraft.GetUntracked())
	}
	s.Improver.Leave(ChatPaneMain)
	if got := s.ComposerDraft.GetUntracked(); got != "pls fix the sender" {
		t.Errorf("undo gave %q", got)
	}
}

func TestPromptThatCannotBeImproved(t *testing.T) {
	app, s, d := startImprover(t)
	d.fail("no model", protocol.MsgMetadataImprovePromptReq)
	s.ComposerDraft.Set("pls fix the sender")
	app.Settle()
	s.Improver.Improve()
	app.WaitFor("text:/could not be improved: .*no model/", 5*time.Second)
	if got := s.ComposerDraft.GetUntracked(); got != "pls fix the sender" || improvement(s) != PromptAsWritten {
		t.Errorf("a failure left %q", got)
	}
	d.fail("", protocol.MsgMetadataImprovePromptReq)
	s.ComposerDraft.Set("fix the sender")
	app.Settle()
	s.Improver.Improve()
	app.WaitFor("text:/would leave this prompt as it is/", 5*time.Second)
	if improvement(s) != PromptAsWritten {
		t.Error("a prompt that came back unchanged can be undone")
	}
}
