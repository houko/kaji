package shell

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/protocol"
)

// runAction performs a keyboard action from state.ShortcutActions (Paseo keyboard-action-dispatcher.ts). It reports false when the action did not apply, as agent.interrupt with no running agent on screen.
func runAction(cx *core.Scope, app *state.AppState, id string) bool {
	sh := app.Shell
	toPane := func(k state.PaneKind) {
		app.ActiveNav.Set(state.NavWorkspace)
		app.ActivePane.Set(k)
	}
	switch id {
	case "command-center.toggle":
		sh.CommandFilesOnly.Set(false)
		app.CommandOpen.Update(func(v bool) bool { return !v })
	case "command-center.files":
		sh.CommandFilesOnly.Set(true)
		app.CommandOpen.Set(true)
	case "sidebar.toggle.left":
		app.SidebarOpen.Update(func(v bool) bool { return !v })
	case "sidebar.toggle.right":
		app.ExplorerOpen.Update(func(v bool) bool { return !v })
	case "view.toggle.focus":
		sh.ToggleFocusMode()
	case "theme.cycle":
		sh.CycleTheme()
	case "settings.open":
		app.ActiveNav.Set(state.NavSettings)
	case "shortcuts.dialog.toggle":
		app.ShortcutsDialogOpen.Update(func(v bool) bool { return !v })
	case "window.new":
		if sh.OpenWindowWithWS != nil {
			sh.OpenWindowWithWS("")
		}
	case "search.chats":
		app.ChatSearchOpen.Update(func(v bool) bool { return !v })
	case "search.content":
		app.ContentSearch.Open.Update(func(v bool) bool { return !v })
	case "pane.find":
		app.PaneFindOpen.Update(func(v bool) bool { return !v })
	case "workspace.new":
		app.NewWorkspaceOpen.Set(true)
	case "workspace.navigate.previous":
		sh.NavigateWorkspace(core.Untracked(cx, sh.VisibleWorkspaceOrder), -1)
	case "workspace.navigate.next":
		sh.NavigateWorkspace(core.Untracked(cx, sh.VisibleWorkspaceOrder), 1)
	case "workspace.navigate.next_attention":
		sh.NavigateNextAttention()
	case "workspace.tab.previous":
		if app.ActivePane.GetUntracked() == state.PaneEditor && len(app.OpenFiles.GetUntracked()) > 1 {
			sh.NavigateFileTab(-1)
		} else {
			sh.NavigateWorkspaceTab(-1)
		}
	case "workspace.tab.next":
		if app.ActivePane.GetUntracked() == state.PaneEditor && len(app.OpenFiles.GetUntracked()) > 1 {
			sh.NavigateFileTab(1)
		} else {
			sh.NavigateWorkspaceTab(1)
		}
	case "workspace.archive":
		if ids := sh.SelectedWorkspaceIDs.GetUntracked(); len(ids) > 0 {
			sh.RequestArchiveWorkspaces(ids)
		} else if wsID := app.SelectedWorkspaceID.GetUntracked(); wsID != "" {
			sh.RequestArchiveWorkspaces([]string{wsID})
		}
	case "workspace.archive.undo":
		sh.UndoLastArchive()
	case "workspace.pin":
		togglePin(app, app.SelectedWorkspaceID.GetUntracked())
	case "workspace.terminal.new":
		if app.SelectedWorkspaceID.GetUntracked() != "" {
			toPane(state.PaneTerminal)
			app.CreateAndAttachTerminal()
		}
	case "file.save":
		if app.ActivePane.GetUntracked() == state.PaneEditor || app.SplitPane.GetUntracked() == state.PaneEditor {
			app.SaveOpenFile()
		}
	case "review.sendNotes":
		if app.SelectedWorkspaceID.GetUntracked() == "" || len(core.Untracked(cx, app.ReviewNotes.Unresolved)) == 0 {
			return false
		}
		toPane(state.PaneDiff)
		app.ReviewNotes.SendMenuOpen.Set(true)
	case "nav.fleet":
		app.ActiveNav.Set(state.NavFleet)
	case "nav.bots":
		app.ActiveNav.Set(state.NavBots)
	case "pane.chat":
		toPane(state.PaneChat)
	case "pane.terminal":
		toPane(state.PaneTerminal)
	case "pane.editor":
		toPane(state.PaneEditor)
	case "pane.diff":
		toPane(state.PaneDiff)
	case "pane.git":
		toPane(state.PaneGit)
	case "pane.browser":
		toPane(state.PaneBrowser)
	case "pane.scripts":
		toPane(state.PaneScripts)
	case "agent.new":
		toPane(state.PaneChat)
		app.SelectedAgentID.Set("")
	case "agent.split.toggle":
		if app.ActiveNav.GetUntracked() != state.NavWorkspace || app.SelectedWorkspaceID.GetUntracked() == "" {
			return false
		}
		app.ToggleAgentSplit()
	case "agent.interrupt":
		if app.ActiveNav.GetUntracked() != state.NavWorkspace {
			return false
		}
		// Escape stops the agent of the chat whose composer last held the keyboard, the split's when it was there.
		if app.FocusedChatPane.GetUntracked() == state.ChatPaneSplit && core.Untracked(cx, app.AgentSplitVisible) {
			if a := core.Untracked(cx, app.SplitAgent); a != nil && (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing) {
				app.StopSplitAgent()
				return true
			}
			return false
		}
		for _, a := range app.Agents.GetUntracked() {
			if a.ID == app.SelectedAgentID.GetUntracked() && (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing) {
				app.StopActiveAgent()
				return true
			}
		}
		return false
	}
	return true
}

// togglePin pins or unpins a workspace (Paseo workspace.pin).
func togglePin(app *state.AppState, wsID string) {
	cl := app.Client()
	if cl == nil || wsID == "" {
		return
	}
	pinned := false
	for _, w := range app.Workspaces.GetUntracked() {
		if w.ID == wsID {
			pinned = w.Pinned
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.PinWorkspace(ctx, wsID, !pinned)
	}()
}
