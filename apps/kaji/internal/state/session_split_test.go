package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionSplitTestState is the composer test state with the split's signals and effects, an implementer and its reviewer in one workspace, and a session of another workspace.
func newSessionSplitTestState(t *testing.T) *AppState {
	t.Helper()
	s := newComposerTestState(mapBackend{})
	cx := s.Scope
	s.timelines = map[string]*core.Signal[[]protocol.TimelineRow]{}
	s.tsync = newTimelineSync()
	s.ActiveNav = core.NewSignal(cx, NavWorkspace)
	s.ActivePane = core.NewSignal(cx, PaneChat)
	s.SideChatID = core.NewSignal(cx, "")
	s.SplitRatio = core.NewSignal(cx, 0.0)
	s.OpenToolPanes = core.NewSignalFunc(cx, []PaneKind(nil), nil)
	s.FocusedChatPane = core.NewSignal(cx, ChatPaneMain)
	s.CompactLayout = core.NewSignal(cx, false)
	s.TerminalDesk = core.NewSignal(cx, (*TerminalDesk)(nil))
	s.TerminalLayout = core.NewSignalFunc(cx, (*workspace.Layout)(nil), sameTerminalLayout)
	s.ComposerOptions = core.NewSignalFunc(cx, map[string]any(nil), nil)
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "se-impl", WorkspaceID: "ws-1", Title: "Implement the parser", UpdatedAt: t0},
		{ID: "se-review", WorkspaceID: "ws-1", Title: "Review the parser", UpdatedAt: t0.Add(time.Minute)},
		{ID: "se-other", WorkspaceID: "ws-2", Title: "Write the docs", UpdatedAt: t0.Add(2 * time.Minute)},
	})
	s.initSessionSplit(cx)
	s.SelectSession("se-impl")
	return s
}

func TestSessionSplitComposerDraftsAreIndependent(t *testing.T) {
	s := newSessionSplitTestState(t)
	s.OpenSessionSplit("se-review")
	if s.SplitPane.GetUntracked() != PaneSessionChat || s.SplitSessionID.GetUntracked() != "se-review" {
		t.Fatalf("split = %q %q, want the reviewer", s.SplitPane.GetUntracked(), s.SplitSessionID.GetUntracked())
	}

	s.ComposerDraft.Set("finish the lexer")
	s.SplitDraft.Set("check the error paths")
	file := protocol.SessionAttachment{Type: "file", Name: "parser.go", Path: "parser.go"}
	s.SplitAttachments.Set([]protocol.SessionAttachment{file})
	if got := s.Chat.Draft(s.Chat.SessionDraftKey("se-impl")); got.Text != "finish the lexer" || len(got.Attachments) != 0 {
		t.Fatalf("main draft = %+v", got)
	}
	if got := s.Chat.Draft(s.Chat.SessionDraftKey("se-review")); got.Text != "check the error paths" || len(got.Attachments) != 1 {
		t.Fatalf("split draft = %+v", got)
	}

	// A send that fails comes back into the split composer, ahead of what was typed there since.
	s.SplitDraft.Set("also the docs")
	s.Chat.RestoreDraft(s.Chat.SessionDraftKey("se-review"), "check the error paths", nil)
	if got := s.SplitDraft.GetUntracked(); got != "check the error paths\n\nalso the docs" {
		t.Fatalf("restored split draft = %q", got)
	}
	if got := s.ComposerDraft.GetUntracked(); got != "finish the lexer" {
		t.Fatalf("the main draft changed to %q", got)
	}

	// Stashing the split composer leaves the main one alone.
	if !s.Chat.StashSplitComposer() {
		t.Fatal("the split composer was not stashed")
	}
	if s.SplitDraft.GetUntracked() != "" || len(s.SplitAttachments.GetUntracked()) != 0 || s.ComposerDraft.GetUntracked() != "finish the lexer" {
		t.Fatalf("after stash: split %q %v, main %q", s.SplitDraft.GetUntracked(), s.SplitAttachments.GetUntracked(), s.ComposerDraft.GetUntracked())
	}
}

func TestSessionSplitSwapExchangesSessionsAndDrafts(t *testing.T) {
	s := newSessionSplitTestState(t)
	s.OpenSessionSplit("se-review")
	s.ComposerDraft.Set("main words")
	s.SplitDraft.Set("split words")

	s.SwapSessionSplit()
	if s.SelectedSessionID.GetUntracked() != "se-review" || s.SplitSessionID.GetUntracked() != "se-impl" {
		t.Fatalf("after swap main %q split %q", s.SelectedSessionID.GetUntracked(), s.SplitSessionID.GetUntracked())
	}
	if s.ComposerDraft.GetUntracked() != "split words" || s.SplitDraft.GetUntracked() != "main words" {
		t.Fatalf("drafts did not follow their sessions: main %q split %q", s.ComposerDraft.GetUntracked(), s.SplitDraft.GetUntracked())
	}

	// Showing the split session in the main view by other means swaps too.
	s.SelectSession("se-impl")
	if s.SplitSessionID.GetUntracked() != "se-review" || s.SplitPane.GetUntracked() != PaneSessionChat {
		t.Fatalf("selecting the split session left split %q %q", s.SplitPane.GetUntracked(), s.SplitSessionID.GetUntracked())
	}

	s.CloseSessionSplit()
	if s.SplitPane.GetUntracked() != "" || s.SplitSessionID.GetUntracked() != "" {
		t.Fatal("ungroup left the split open")
	}
}

func TestSessionSplitOpenRules(t *testing.T) {
	s := newSessionSplitTestState(t)

	// The session on screen cannot open beside itself; a session of another workspace can.
	s.OpenSessionSplit("se-impl")
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("the selected session opened in the split")
	}
	s.OpenSessionSplit("se-other")
	if s.SplitSessionID.GetUntracked() != "se-other" {
		t.Fatalf("split = %q, want the other workspace's session", s.SplitSessionID.GetUntracked())
	}

	// The toggle closes the split, then opens the most recent other session: the last one shown in the main view, else the latest updated.
	s.ToggleSessionSplit()
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("the toggle did not close the split")
	}
	s.ToggleSessionSplit()
	if got := s.SplitSessionID.GetUntracked(); got != "se-other" {
		t.Fatalf("toggle opened %q, want the latest updated session", got)
	}
	s.CloseSessionSplit()
	s.SelectSession("se-review")
	s.SelectSession("se-impl")
	s.ToggleSessionSplit()
	if got := s.SplitSessionID.GetUntracked(); got != "se-review" {
		t.Fatalf("toggle opened %q, want the session shown last", got)
	}

	// A workspace row opens its own most recent session other than the one on screen.
	s.CloseSessionSplit()
	s.OpenWorkspaceInSplit("ws-1")
	if got := s.SplitSessionID.GetUntracked(); got != "se-review" {
		t.Fatalf("workspace row opened %q", got)
	}

	// Archiving the split session closes the split.
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		out := append([]protocol.SessionSnapshot(nil), list...)
		out[1].Archived = true
		return out
	})
	if s.SplitPane.GetUntracked() != "" || s.SplitSessionID.GetUntracked() != "" {
		t.Fatal("the split kept an archived session")
	}
	if s.CanOpenWorkspaceInSplit("ws-1") {
		t.Fatal("an archived session counts as one to open")
	}

	// Side chats keep their own pane.
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		return append(append([]protocol.SessionSnapshot(nil), list...), protocol.SessionSnapshot{ID: "se-side", WorkspaceID: "ws-1", SideChatOf: "se-impl"})
	})
	s.OpenSessionSplit("se-side")
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("a side chat opened as a session split")
	}

}

func TestSessionSplitLayoutPersistsAndDropsGoneSessions(t *testing.T) {
	s := newSessionSplitTestState(t)
	sh := &ShellUIState{app: s}

	sh.applyPanes(WorkspaceLayout{ActivePane: PaneChat, SplitPane: PaneSessionChat, SplitSession: "se-review", SplitRatio: 0.4})
	if s.SplitPane.GetUntracked() != PaneSessionChat || s.SplitSessionID.GetUntracked() != "se-review" || s.SplitRatio.GetUntracked() != 0.4 {
		t.Fatalf("restored split %q %q %v", s.SplitPane.GetUntracked(), s.SplitSessionID.GetUntracked(), s.SplitRatio.GetUntracked())
	}

	// A session that is gone, or archived, leaves no split; the ratio stays for the next split.
	sh.applyPanes(WorkspaceLayout{ActivePane: PaneChat, SplitPane: PaneSessionChat, SplitSession: "se-deleted", SplitRatio: 0.3})
	if s.SplitPane.GetUntracked() != "" || s.SplitSessionID.GetUntracked() != "" || s.SplitRatio.GetUntracked() != 0.3 {
		t.Fatalf("a gone session restored split %q %q %v", s.SplitPane.GetUntracked(), s.SplitSessionID.GetUntracked(), s.SplitRatio.GetUntracked())
	}

	if sameLayout(WorkspaceLayout{SplitPane: PaneSessionChat, SplitSession: "se-review"}, WorkspaceLayout{SplitPane: PaneSessionChat, SplitSession: "se-impl"}) {
		t.Fatal("layouts with different split sessions compare equal")
	}
	if sameLayout(WorkspaceLayout{SplitRatio: 0.4}, WorkspaceLayout{SplitRatio: 0.5}) {
		t.Fatal("layouts with different split ratios compare equal")
	}
}

func TestPresenceReportsSplitSession(t *testing.T) {
	p := newPresenceTracker("desktop", true, time.Now())
	if !p.setSplitSession("se-review", time.Now()) {
		t.Fatal("a new split session is not a change")
	}
	if p.setSplitSession("se-review", time.Now()) {
		t.Fatal("the same split session is a change")
	}
	if hb := p.heartbeat(); hb.SplitSessionID != "se-review" {
		t.Fatalf("heartbeat split session = %q", hb.SplitSessionID)
	}
}
