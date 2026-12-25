package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// newPaneTestState is the session split's test state with the header's pane signals and the effect that opens a tool pane's tab as it shows.
func newPaneTestState(t *testing.T) *AppState {
	t.Helper()
	s := newSessionSplitTestState(t)
	cx := s.Scope
	s.DiffUnified = core.NewSignal(cx, false)
	s.Shell = &ShellUIState{app: s}
	s.Shell.watchToolPanes(cx)
	return s
}

func wantPanes(t *testing.T, s *AppState, active, split PaneKind, tools ...PaneKind) {
	t.Helper()
	if got := s.ActivePane.GetUntracked(); got != active {
		t.Fatalf("active pane = %q, want %q", got, active)
	}
	if got := s.SplitPane.GetUntracked(); got != split {
		t.Fatalf("split pane = %q, want %q", got, split)
	}
	if got := s.OpenToolPanes.GetUntracked(); !slices.Equal(got, tools) {
		t.Fatalf("open tool panes = %v, want %v", got, tools)
	}
}

func TestToolPanesOpenAsTheyShowAndCloseWithTheirTab(t *testing.T) {
	s := newPaneTestState(t)
	// Only chat stays pinned. Reopening a document selects the same tab.
	s.ActivePane.Set(PaneDesign)
	wantPanes(t, s, PaneDesign, "", PaneDesign)
	s.ActivePane.Set(PaneDiff)
	s.ActivePane.Set(PaneGit)
	s.ActivePane.Set(PaneDesign)
	wantPanes(t, s, PaneDesign, "", PaneDesign, PaneDiff, PaneGit)
	s.Shell.CloseToolPane(PaneDesign)
	wantPanes(t, s, PaneChat, "", PaneDiff, PaneGit)
	s.Shell.CloseToolPane(PaneDiff)
	s.Shell.CloseToolPane(PaneGit)
	s.ActivePane.Set(PaneTerminal)
	s.SplitPane.Set(PaneEditor)
	s.ActivePane.Set(PaneChat)
	wantPanes(t, s, PaneChat, PaneEditor, PaneTerminal, PaneEditor)
	// Closing a tab that is not on screen leaves the view as it is; closing the split's closes the split.
	s.Shell.CloseToolPane(PaneTerminal)
	wantPanes(t, s, PaneChat, PaneEditor, PaneEditor)
	s.Shell.CloseToolPane(PaneEditor)
	wantPanes(t, s, PaneChat, "")
	// Closing the main view's tool pane goes back to the chat.
	s.ActivePane.Set(PaneBrowser)
	s.Shell.CloseToolPane(PaneBrowser)
	wantPanes(t, s, PaneChat, "")
}

func TestTogglePaneGoesBackToThePaneBefore(t *testing.T) {
	s := newPaneTestState(t)
	s.ActivePane.Set(PaneGit)
	s.Shell.TogglePane(PaneDiff)
	wantPanes(t, s, PaneDiff, "", PaneGit, PaneDiff)
	s.Shell.TogglePane(PaneDiff)
	wantPanes(t, s, PaneGit, "", PaneGit, PaneDiff)

	// The terminal toggles open with its tab; back from Review it would go to the terminal, but its tab closed meanwhile, so it goes to the chat.
	s.Shell.TogglePane(PaneTerminal)
	wantPanes(t, s, PaneTerminal, "", PaneGit, PaneDiff, PaneTerminal)
	s.Shell.TogglePane(PaneDiff)
	s.Shell.CloseToolPane(PaneTerminal)
	s.Shell.TogglePane(PaneDiff)
	wantPanes(t, s, PaneChat, "", PaneGit, PaneDiff)

	// Away from the workspace view, the toggle shows the pane rather than leaving it.
	s.ActivePane.Set(PaneDiff)
	s.ActiveNav.Set(NavSettings)
	s.Shell.TogglePane(PaneDiff)
	if s.ActiveNav.GetUntracked() != NavWorkspace {
		t.Fatal("the toggle did not bring the workspace view back")
	}
	wantPanes(t, s, PaneDiff, "", PaneGit, PaneDiff)

	// Without a workspace there is nothing to toggle.
	s.SelectedWorkspaceID.Set("")
	if s.Shell.TogglePane(PaneTerminal) {
		t.Fatal("the toggle applied without a workspace")
	}
}

func TestReviewSplitAndCloseSplit(t *testing.T) {
	s := newPaneTestState(t)
	if s.CloseSplit() {
		t.Fatal("CloseSplit applied with no split")
	}
	// Review in the main view moves aside for the chat and shows unified beside it.
	s.ActivePane.Set(PaneDiff)
	s.ToggleReviewSplit()
	wantPanes(t, s, PaneChat, PaneDiff, PaneDiff)
	if !s.DiffUnified.GetUntracked() {
		t.Fatal("the Review split should show the diff unified")
	}
	if !core.Untracked(s.Scope, s.SplitOpen) {
		t.Fatal("SplitOpen is false with Review beside the chat")
	}
	s.ToggleReviewSplit()
	wantPanes(t, s, PaneChat, "", PaneDiff)

	// It replaces a session in the split, and CloseSplit closes either.
	s.OpenSessionSplit("se-review")
	s.ToggleReviewSplit()
	wantPanes(t, s, PaneChat, PaneDiff, PaneDiff)
	if s.SplitSessionID.GetUntracked() != "" {
		t.Fatalf("the session split was left behind: %q", s.SplitSessionID.GetUntracked())
	}
	s.OpenSessionSplit("se-review")
	if !s.CloseSplit() || s.SplitPane.GetUntracked() != "" || s.SplitSessionID.GetUntracked() != "" {
		t.Fatalf("CloseSplit left %q %q", s.SplitPane.GetUntracked(), s.SplitSessionID.GetUntracked())
	}
	// A compact window shows no split.
	s.SplitPane.Set(PaneDiff)
	s.CompactLayout.Set(true)
	if core.Untracked(s.Scope, s.SplitOpen) {
		t.Fatal("SplitOpen in a compact window")
	}
}

func TestLayoutRemembersToolPanes(t *testing.T) {
	s := newPaneTestState(t)
	s.Shell.applyPanes(WorkspaceLayout{ActivePane: PaneGit, ToolPanes: []PaneKind{PaneScripts, PaneTerminal}})
	wantPanes(t, s, PaneGit, "", PaneScripts, PaneTerminal, PaneGit)
	// Earlier versions persisted Design as a closable tool. Keep its active view without duplicating it.
	old := WorkspaceLayout{ActivePane: PaneDesign, SplitPane: PaneDiff, ToolPanes: []PaneKind{PaneEditor, PaneDesign, PaneBrowser}}
	s.Shell.applyPanes(old)
	wantPanes(t, s, PaneDesign, PaneDiff, PaneEditor, PaneDesign, PaneBrowser, PaneDiff)
	if !slices.Equal(old.ToolPanes, []PaneKind{PaneEditor, PaneDesign, PaneBrowser}) {
		t.Fatal("restoring modified the saved layout")
	}
	// A layout saved before the tool panes were remembered has them only as the panes it shows.
	s.Shell.applyPanes(WorkspaceLayout{ActivePane: PaneTerminal})
	wantPanes(t, s, PaneTerminal, "", PaneTerminal)

	if sameLayout(WorkspaceLayout{ToolPanes: []PaneKind{PaneTerminal}}, WorkspaceLayout{ToolPanes: []PaneKind{PaneEditor}}) {
		t.Fatal("layouts with other tool panes compare the same")
	}
	if !sameLayout(WorkspaceLayout{OpenFiles: []string{"a.go"}, ToolPanes: []PaneKind{PaneEditor}}, WorkspaceLayout{OpenFiles: []string{"a.go"}, ToolPanes: []PaneKind{PaneEditor}}) {
		t.Fatal("equal layouts compare different")
	}
}
