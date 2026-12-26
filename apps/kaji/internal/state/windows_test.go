package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every window keeps its own drafts of the composers it shows, and writing them leaves those of the other windows.
func TestWindowsKeepEachOthersDrafts(t *testing.T) {
	store, q := core.NewStore(mapBackend{}), &postQueue{}
	one, two := newComposerTestWindow(store, q.post), newComposerTestWindow(store, q.post)
	stored := core.NewPersisted(newRootOver(store, q), "kaji.composerDrafts", map[string]ComposerDraftEntry{}, core.PersistOptions{})
	text := func(id string) string { return stored.GetUntracked()["local/session:"+id].Text }
	one.SelectedSessionID.Set("se-1")
	two.SelectedSessionID.Set("se-2")
	one.ComposerDraft.Set("written in the first window")
	q.drainUntil(t, "the first draft is stored", func() bool { return text("se-1") != "" })
	two.ComposerDraft.Set("written in the second window")
	q.drainUntil(t, "the second draft is stored", func() bool { return text("se-2") != "" })
	if got := text("se-1"); got != "written in the first window" {
		t.Fatalf("the first window's draft is stored as %q", got)
	}
	two.SelectedSessionID.Set("se-1")
	if got := two.ComposerDraft.GetUntracked(); got != "written in the first window" {
		t.Fatalf("the second window opens the session with the draft %q", got)
	}
	if len(two.Chat.unsaved) != 0 {
		t.Fatalf("the second window writes the drafts of %v, which it only shows", two.Chat.unsaved)
	}

	// A message sent from one window does not come back as a draft in the other.
	two.SelectedSessionID.Set("se-2")
	one.ComposerDraft.Set("")
	q.drainUntil(t, "the sent draft is gone", func() bool { return text("se-1") == "" })
	two.ComposerDraft.Set("written on")
	q.drainUntil(t, "the second draft is stored again", func() bool { return text("se-2") == "written on" })
	two.SelectedSessionID.Set("se-1")
	if got := two.ComposerDraft.GetUntracked(); got != "" || text("se-1") != "" {
		t.Fatalf("the sent message is a draft again: %q, stored %q", got, text("se-1"))
	}
}

func TestWindowsKeepEachOthersReadMarks(t *testing.T) {
	store, q := core.NewStore(mapBackend{}), &postQueue{}
	one, two := newComposerTestWindow(store, q.post), newComposerTestWindow(store, q.post)
	stored := core.NewPersisted(newRootOver(store, q), "kaji.readMarks", map[string]int64{}, core.PersistOptions{})
	mark := func(id string) int64 { return stored.GetUntracked()["local/session:"+id] }
	one.Chat.Read.Set("se-1", 40)
	q.drainUntil(t, "the first mark is stored", func() bool { return mark("se-1") == 40 })
	two.Chat.Read.Set("se-2", 7)
	q.drainUntil(t, "the second mark is stored", func() bool { return mark("se-2") == 7 })
	if got := mark("se-1"); got != 40 {
		t.Fatalf("the first window's mark is stored as %d", got)
	}
	if got := two.Chat.Read.At("se-1"); got != 40 {
		t.Fatalf("the second window takes the session as read as far as %d", got)
	}
}

func newRootOver(store *core.Store, q *postQueue) *core.Scope {
	return core.NewRoot(core.RootOptions{Storage: store, Post: q.post})
}

// Opening a session reads it, also while the one opened before it is still being marked as read.
func TestSessionsOpenedInQuickSuccessionAreAllRead(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	unread := func(id, workspace string) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: id, WorkspaceID: workspace, Status: protocol.SessionStatusIdle, AttentionRequired: true, AttentionReason: protocol.AttentionFinished}
	}
	s.Sessions.Set([]protocol.SessionSnapshot{unread("session-a", "a"), unread("session-b", "b")})
	s.ConnStatus.Set("connected")
	app.Settle()
	release := d.hold(protocol.MsgClearSessionAttentionReq)
	defer release()
	s.SelectWorkspace("a")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgClearSessionAttentionReq) == 1 })
	s.SelectWorkspace("b")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgClearSessionAttentionReq) == 2 })
}

// A session the daemon did not archive keeps what was written in its composer, and how far it was read.
func TestSessionThatStaysKeepsItsDraft(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	s.ComposerDraft.Set("not sent yet")
	s.Chat.Read.Set("session-a", 12)
	app.Settle()
	d.fail("the disk is full", protocol.MsgArchiveSessionReq)
	s.ArchiveSession("session-a")
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgArchiveSessionReq) == 1 })
	settleAnswers(app)
	if draft, read := s.Chat.Draft(s.Chat.SessionDraftKey("session-a")).Text, s.Chat.Read.At("session-a"); draft != "not sent yet" || read != 12 {
		t.Fatalf("the session keeps the draft %q and is read as far as %d", draft, read)
	}
}
