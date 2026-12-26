package state

import (
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDesktopHistoryBranchesAndResetsPerHost(t *testing.T) {
	var history desktopHistory
	for i := range 80 {
		loc := desktopLocation{nav: NavWorkspace, workspace: strconv.Itoa(i)}
		history.visit("local", loc)
		history.visit("local", loc)
	}
	if len(history.entries) != 64 || history.entries[0].workspace != "16" || history.index != 63 {
		t.Fatal("history failed to bound or deduplicate consecutive locations")
	}
	history.index = 2
	history.visit("local", desktopLocation{nav: NavFleet})
	if len(history.entries) != 4 || history.entries[3].nav != NavFleet {
		t.Fatal("new destination did not replace forward history")
	}
	history.visit("remote", desktopLocation{nav: NavHome})
	if history.index != 0 || len(history.entries) != 1 || history.entries[0].nav != NavHome {
		t.Fatal("locations crossed host boundary")
	}
}

func TestDesktopNavigationRespectsSessionAndTabLifetime(t *testing.T) {
	s := newPaneTestState(t)
	cx, sh := s.Scope, s.Shell
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1"}})
	sh.CanGoBack = core.NewSignal(cx, false)
	sh.CanGoForward = core.NewSignal(cx, false)
	sh.FocusMode = core.NewSignal(cx, false)
	sh.TerminalDock = core.NewSignal(cx, "")
	sh.watchDesktopNavigation(cx)
	s.SelectSession("se-review")
	s.ActivePane.Set(PaneDesign)
	if !sh.Navigate(-1) || s.SelectedSessionID.GetUntracked() != "se-review" || s.ActivePane.GetUntracked() != PaneChat {
		t.Fatal("back did not restore the reviewer's chat")
	}
	if !sh.Navigate(-1) || s.SelectedSessionID.GetUntracked() != "se-impl" {
		t.Fatal("back did not restore the original session")
	}
	if !sh.Navigate(1) || s.SelectedSessionID.GetUntracked() != "se-review" {
		t.Fatal("forward did not restore the selected session")
	}
	s.ActivePane.Set(PaneTerminal)
	s.ActivePane.Set(PaneChat)
	sh.CloseToolPane(PaneTerminal)
	if sh.Navigate(1) {
		t.Fatal("new destination retained forward history")
	}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-impl", WorkspaceID: "ws-1"}, {ID: "se-review", WorkspaceID: "ws-1", Archived: true}})
	if !sh.Navigate(-1) || s.SelectedSessionID.GetUntracked() != "se-impl" {
		t.Fatal("history reopened an archived session")
	}
	if sh.Navigate(1) {
		t.Fatal("forward navigated to an archived session")
	}
	if !sh.ToggleTerminalDock() || sh.TerminalDock.GetUntracked() != "ws-1" {
		t.Fatal("dock has no owner")
	}
	s.SelectedWorkspaceID.Set("ws-2")
	if sh.TerminalDock.GetUntracked() != "" {
		t.Fatal("dock followed the user to a different workspace")
	}
	s.ActiveHostID.Set("remote")
	if sh.CanGoBack.GetUntracked() || sh.CanGoForward.GetUntracked() {
		t.Fatal("host switch left navigation available")
	}
}

func TestHistorySkipsClosedFilesAndTerminals(t *testing.T) {
	s := newPaneTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1"}})
	s.OpenFiles = core.NewSignalFunc(s.Scope, []OpenFileTab{{Path: "open.go"}}, nil)
	s.ActivePane.Set(PaneEditor)
	loc := desktopLocation{workspace: "ws-1", nav: NavWorkspace, pane: PaneEditor, file: "open.go"}
	if !loc.available(s) {
		t.Fatal("did not recognize the open editor")
	}
	loc.file = "closed.go"
	if loc.available(s) {
		t.Fatal("history would reopen a closed file")
	}
	loc.file, loc.pane = "", PaneTerminal
	if loc.available(s) {
		t.Fatal("history would launch a new terminal")
	}
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Archived: true}})
	loc.pane = PaneChat
	if loc.available(s) {
		t.Fatal("history would reopen an archived workspace")
	}
}

func TestTerminalListCannotUndoNewerEvents(t *testing.T) {
	s := newPaneTestState(t)
	s.Terminals = core.NewSignalFunc(s.Scope, []protocol.TerminalInfo(nil), nil)
	s.ActiveTerminalID = core.NewSignal(s.Scope, "")
	before := s.terminalRevision
	s.upsertTerminal(protocol.TerminalInfo{ID: "new", WorkspaceID: "ws-1"})
	s.applyTerminalList(before, nil)
	if entries := s.Terminals.GetUntracked(); len(entries) != 1 || entries[0].ID != "new" {
		t.Fatalf("stale empty response removed the new shell: %v", entries)
	}
	s.applyTerminalList(s.terminalRevision, []protocol.TerminalInfo{{ID: "other", WorkspaceID: "ws-1"}})
	if entries := s.Terminals.GetUntracked(); len(entries) != 1 || entries[0].ID != "other" {
		t.Fatalf("a fresh response did not replace the list: %v", entries)
	}
	s.SelectedWorkspaceID.Set("ws-2")
	s.activateTerminal(protocol.TerminalInfo{ID: "late", WorkspaceID: "ws-1"})
	if s.ActiveTerminalID.GetUntracked() == "late" {
		t.Fatal("delayed terminal attachment changed workspaces")
	}
}
