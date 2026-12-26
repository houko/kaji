package approot

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RunAction performs a keyboard action from state.ShortcutActions (Paseo keyboard-action-dispatcher.ts): by its Run when it has one, else here. It reports false when the action did not apply, as session.interrupt with no running session on screen.
func RunAction(cx *core.Scope, app *state.AppState, id string) bool {
	if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
		return a.Run(app)
	}
	sh := app.Shell
	toPane := func(k state.PaneKind) {
		app.ActiveNav.Set(state.NavWorkspace)
		app.ActivePane.Set(k)
	}
	switch id {
	case "command-center.toggle":
		sh.CommandFilesOnly.Set(false)
		sh.CommandComposerOnly.Set(false)
		sh.CommandWorkspacesOnly.Set(false)
		app.CommandOpen.Update(func(v bool) bool { return !v })
	case "command-center.files":
		sh.CommandComposerOnly.Set(false)
		sh.CommandWorkspacesOnly.Set(false)
		sh.CommandFilesOnly.Set(true)
		app.CommandOpen.Set(true)
	case "sidebar.toggle.left":
		app.ToggleTasks()
	case "sidebar.toggle.right":
		app.ExplorerOpen.Update(func(v bool) bool { return !v })
	case "view.toggle.focus":
		sh.ToggleFocusMode()
	case "theme.cycle":
		sh.CycleTheme()
	case "settings.open":
		app.OpenSetting("")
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
	case "workspace.pin":
		sh.TogglePin(app.SelectedWorkspaceID.GetUntracked())
	case "workspace.terminal.new":
		if app.SelectedWorkspaceID.GetUntracked() != "" {
			toPane(state.PaneTerminal)
			app.CreateAndAttachTerminal()
		}
	case "file.save":
		if app.ActivePane.GetUntracked() == state.PaneEditor || app.SplitPane.GetUntracked() == state.PaneEditor {
			app.SaveOpenFile()
		}
	case "nav.fleet":
		app.ActiveNav.Set(state.NavFleet)
	case "session.new":
		toPane(state.PaneChat)
		app.StartNewSessionDraft()
	case "session.split.toggle":
		if app.ActiveNav.GetUntracked() != state.NavWorkspace || app.SelectedWorkspaceID.GetUntracked() == "" {
			return false
		}
		app.ToggleSessionSplit()
	case "session.interrupt":
		if app.ActiveNav.GetUntracked() != state.NavWorkspace {
			return false
		}
		// Escape stops the session of the chat whose composer last held the keyboard, the split's when it was there.
		if app.FocusedChatPane.GetUntracked() == state.ChatPaneSplit && core.Untracked(cx, app.SessionSplitVisible) {
			if a := core.Untracked(cx, app.SplitSession); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
				app.StopSplitSession()
				return true
			}
			return false
		}
		for _, a := range app.Sessions.GetUntracked() {
			if a.ID == app.SelectedSessionID.GetUntracked() && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
				app.StopActiveSession()
				return true
			}
		}
		return false
	}
	return true
}
