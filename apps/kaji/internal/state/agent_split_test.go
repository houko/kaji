package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newAgentSplitTestState is the composer test state with the split's signals and effects, an implementer and its reviewer in one workspace, and an agent of another workspace.
func newAgentSplitTestState(t *testing.T) *AppState {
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
	s.Agents.Set([]protocol.AgentSnapshot{
		{ID: "ag-impl", WorkspaceID: "ws-1", Title: "Implement the parser", UpdatedAt: t0},
		{ID: "ag-review", WorkspaceID: "ws-1", Title: "Review the parser", UpdatedAt: t0.Add(time.Minute)},
		{ID: "ag-other", WorkspaceID: "ws-2", Title: "Write the docs", UpdatedAt: t0.Add(2 * time.Minute)},
	})
	s.initAgentSplit(cx)
	s.SelectAgent("ag-impl")
	return s
}

func TestAgentSplitComposerDraftsAreIndependent(t *testing.T) {
	s := newAgentSplitTestState(t)
	s.OpenAgentSplit("ag-review")
	if s.SplitPane.GetUntracked() != PaneAgentChat || s.SplitAgentID.GetUntracked() != "ag-review" {
		t.Fatalf("split = %q %q, want the reviewer", s.SplitPane.GetUntracked(), s.SplitAgentID.GetUntracked())
	}

	s.ComposerDraft.Set("finish the lexer")
	s.SplitDraft.Set("check the error paths")
	file := protocol.AgentAttachment{Type: "file", Name: "parser.go", Path: "parser.go"}
	s.SplitAttachments.Set([]protocol.AgentAttachment{file})
	if got := s.Chat.Draft(s.Chat.AgentDraftKey("ag-impl")); got.Text != "finish the lexer" || len(got.Attachments) != 0 {
		t.Fatalf("main draft = %+v", got)
	}
	if got := s.Chat.Draft(s.Chat.AgentDraftKey("ag-review")); got.Text != "check the error paths" || len(got.Attachments) != 1 {
		t.Fatalf("split draft = %+v", got)
	}

	// A send that fails comes back into the split composer, ahead of what was typed there since.
	s.SplitDraft.Set("also the docs")
	s.Chat.RestoreDraft(s.Chat.AgentDraftKey("ag-review"), "check the error paths", nil)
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

func TestAgentSplitSwapExchangesAgentsAndDrafts(t *testing.T) {
	s := newAgentSplitTestState(t)
	s.OpenAgentSplit("ag-review")
	s.ComposerDraft.Set("main words")
	s.SplitDraft.Set("split words")

	s.SwapAgentSplit()
	if s.SelectedAgentID.GetUntracked() != "ag-review" || s.SplitAgentID.GetUntracked() != "ag-impl" {
		t.Fatalf("after swap main %q split %q", s.SelectedAgentID.GetUntracked(), s.SplitAgentID.GetUntracked())
	}
	if s.ComposerDraft.GetUntracked() != "split words" || s.SplitDraft.GetUntracked() != "main words" {
		t.Fatalf("drafts did not follow their agents: main %q split %q", s.ComposerDraft.GetUntracked(), s.SplitDraft.GetUntracked())
	}

	// Showing the split agent in the main view by other means swaps too.
	s.SelectAgent("ag-impl")
	if s.SplitAgentID.GetUntracked() != "ag-review" || s.SplitPane.GetUntracked() != PaneAgentChat {
		t.Fatalf("selecting the split agent left split %q %q", s.SplitPane.GetUntracked(), s.SplitAgentID.GetUntracked())
	}

	s.CloseAgentSplit()
	if s.SplitPane.GetUntracked() != "" || s.SplitAgentID.GetUntracked() != "" {
		t.Fatal("ungroup left the split open")
	}
}

func TestAgentSplitOpenRules(t *testing.T) {
	s := newAgentSplitTestState(t)

	// The agent on screen cannot open beside itself; an agent of another workspace can.
	s.OpenAgentSplit("ag-impl")
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("the selected agent opened in the split")
	}
	s.OpenAgentSplit("ag-other")
	if s.SplitAgentID.GetUntracked() != "ag-other" {
		t.Fatalf("split = %q, want the other workspace's agent", s.SplitAgentID.GetUntracked())
	}

	// The toggle closes the split, then opens the most recent other agent: the last one shown in the main view, else the latest updated.
	s.ToggleAgentSplit()
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("the toggle did not close the split")
	}
	s.ToggleAgentSplit()
	if got := s.SplitAgentID.GetUntracked(); got != "ag-other" {
		t.Fatalf("toggle opened %q, want the latest updated agent", got)
	}
	s.CloseAgentSplit()
	s.SelectAgent("ag-review")
	s.SelectAgent("ag-impl")
	s.ToggleAgentSplit()
	if got := s.SplitAgentID.GetUntracked(); got != "ag-review" {
		t.Fatalf("toggle opened %q, want the agent shown last", got)
	}

	// A workspace row opens its own most recent agent other than the one on screen.
	s.CloseAgentSplit()
	s.OpenWorkspaceInSplit("ws-1")
	if got := s.SplitAgentID.GetUntracked(); got != "ag-review" {
		t.Fatalf("workspace row opened %q", got)
	}

	// Archiving the split agent closes the split.
	s.Agents.Update(func(list []protocol.AgentSnapshot) []protocol.AgentSnapshot {
		out := append([]protocol.AgentSnapshot(nil), list...)
		out[1].Archived = true
		return out
	})
	if s.SplitPane.GetUntracked() != "" || s.SplitAgentID.GetUntracked() != "" {
		t.Fatal("the split kept an archived agent")
	}
	if s.CanOpenWorkspaceInSplit("ws-1") {
		t.Fatal("an archived agent counts as one to open")
	}

	// Side chats keep their own pane.
	s.Agents.Update(func(list []protocol.AgentSnapshot) []protocol.AgentSnapshot {
		return append(append([]protocol.AgentSnapshot(nil), list...), protocol.AgentSnapshot{ID: "ag-side", WorkspaceID: "ws-1", SideChatOf: "ag-impl"})
	})
	s.OpenAgentSplit("ag-side")
	if s.SplitPane.GetUntracked() != "" {
		t.Fatal("a side chat opened as an agent split")
	}

}

func TestAgentSplitLayoutPersistsAndDropsGoneAgents(t *testing.T) {
	s := newAgentSplitTestState(t)
	sh := &ShellUIState{app: s}

	sh.applyPanes(WorkspaceLayout{ActivePane: PaneChat, SplitPane: PaneAgentChat, SplitAgent: "ag-review", SplitRatio: 0.4})
	if s.SplitPane.GetUntracked() != PaneAgentChat || s.SplitAgentID.GetUntracked() != "ag-review" || s.SplitRatio.GetUntracked() != 0.4 {
		t.Fatalf("restored split %q %q %v", s.SplitPane.GetUntracked(), s.SplitAgentID.GetUntracked(), s.SplitRatio.GetUntracked())
	}

	// An agent that is gone, or archived, leaves no split; the ratio stays for the next split.
	sh.applyPanes(WorkspaceLayout{ActivePane: PaneChat, SplitPane: PaneAgentChat, SplitAgent: "ag-deleted", SplitRatio: 0.3})
	if s.SplitPane.GetUntracked() != "" || s.SplitAgentID.GetUntracked() != "" || s.SplitRatio.GetUntracked() != 0.3 {
		t.Fatalf("a gone agent restored split %q %q %v", s.SplitPane.GetUntracked(), s.SplitAgentID.GetUntracked(), s.SplitRatio.GetUntracked())
	}

	if sameLayout(WorkspaceLayout{SplitPane: PaneAgentChat, SplitAgent: "ag-review"}, WorkspaceLayout{SplitPane: PaneAgentChat, SplitAgent: "ag-impl"}) {
		t.Fatal("layouts with different split agents compare equal")
	}
	if sameLayout(WorkspaceLayout{SplitRatio: 0.4}, WorkspaceLayout{SplitRatio: 0.5}) {
		t.Fatal("layouts with different split ratios compare equal")
	}
}

func TestPresenceReportsSplitAgent(t *testing.T) {
	p := newPresenceTracker("desktop", true, time.Now())
	if !p.setSplitAgent("ag-review", time.Now()) {
		t.Fatal("a new split agent is not a change")
	}
	if p.setSplitAgent("ag-review", time.Now()) {
		t.Fatal("the same split agent is a change")
	}
	if hb := p.heartbeat(); hb.SplitAgentID != "ag-review" {
		t.Fatalf("heartbeat split agent = %q", hb.SplitAgentID)
	}
}
