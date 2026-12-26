package state

// paneShortcuts switch the open workspace's pane, find in it, and open or close the split beside it.
var paneShortcuts = []ShortcutAction{
	// The repository view finds in its history with the same key.
	{ID: "pane.find", Default: "mod+f", Group: ShortcutGroupGeneral, Live: func(app *AppState) bool { return app.ActivePane.Get() != PaneRepository }, Run: func(app *AppState) bool {
		app.PaneFindOpen.Update(func(v bool) bool { return !v })
		return true
	}},

	// mod+1 to mod+9 are left for the workspaces, so the panes take them with Alt, in the same order.
	{ID: "pane.chat", Default: "mod+alt+1", Group: ShortcutGroupPanes, Run: showPane(PaneChat)},
	{ID: "pane.terminal", Default: "mod+alt+2", Group: ShortcutGroupPanes, Run: showPane(PaneTerminal)},
	{ID: "pane.editor", Default: "mod+alt+3", Group: ShortcutGroupPanes, Run: showPane(PaneEditor)},
	{ID: "pane.diff", Default: "mod+alt+4", Group: ShortcutGroupPanes, Run: showPane(PaneDiff)},
	{ID: "pane.git", Default: "mod+alt+5", Group: ShortcutGroupPanes, Run: showPane(PaneGit)},
	{ID: "pane.browser", Default: "mod+alt+6", Group: ShortcutGroupPanes, Run: showPane(PaneBrowser)},
	{ID: "pane.scripts", Default: "mod+alt+7", Group: ShortcutGroupPanes, Run: showPane(PaneScripts)},
	{ID: "pane.design", Default: "mod+alt+8", Group: ShortcutGroupPanes, Run: showPane(PaneDesign)},
	{ID: "pane.repository", Default: "mod+alt+9", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.RepositoryPaneAvailable() }, Run: showPane(PaneRepository)},
	{ID: "pane.deploy", Default: "mod+alt+0", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.DeployPaneAvailable() }, Run: showPane(PaneDeploy)},
	{ID: "pane.review.toggle", Default: "mod+d", Group: ShortcutGroupPanes, Run: togglePane(PaneDiff)},
	{ID: "pane.terminal.toggle", Default: "mod+j", Group: ShortcutGroupPanes, Run: togglePane(PaneTerminal)},

	{ID: "script.main.toggle", Default: "mod+alt+r", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { _, ok := app.MainScript(); return ok }, Run: func(app *AppState) bool {
		st, ok := mainScript(app.ScriptRuns.GetUntracked())
		if ok {
			app.ToggleScript(st)
		}
		return ok
	}},

	{ID: "browser.address", Default: "mod+l", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.paneShown(PaneBrowser) }, Run: func(app *AppState) bool { return app.Browser.EditAddress() }},
	{ID: "browser.reload", Default: "mod+r", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.paneShown(PaneBrowser) }, Run: func(app *AppState) bool { return app.Browser.ReloadShown() }},
	{ID: "browser.tab.reopen", Default: "mod+alt+shift+t", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.paneShown(PaneBrowser) && app.Browser.CanReopenTab() }, Run: func(app *AppState) bool { return app.Browser.ReopenTab() }},

	{ID: "split.review", Default: "mod+\\", Group: ShortcutGroupPanes, Run: func(app *AppState) bool { return app.ToggleReviewSplit() }},
	// mod+w is bound only while a split shows, so it closes the window otherwise, as the File menu's Close Window does.
	{ID: "split.close", Default: "mod+w", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.SplitOpen() }, Run: func(app *AppState) bool { return app.CloseSplit() }},
}

// LaunchTerminalPrefix identifies a terminal launch followed by its optional profile ID.
const LaunchTerminalPrefix = "terminal:"

// OpenPane targets the current workspace. Home has no visible target, so resolve it against active workspaces before changing the destination.
func (s *AppState) OpenPane(k PaneKind) {
	if id := s.SelectedWorkspaceID.GetUntracked(); id != "" && s.ActiveNav.GetUntracked() != NavHome {
		s.OpenWorkspacePane(id, k)
		return
	}
	var id string
	for _, ws := range s.Workspaces.GetUntracked() {
		if ws.Archived {
			continue
		}
		if id != "" {
			s.Shell.PanePicker.Set(k)
			return
		}
		id = ws.ID
	}
	if id != "" {
		s.OpenWorkspacePane(id, k)
		return
	}
	launch := string(k)
	if k == PaneTerminal {
		launch = LaunchTerminalPrefix
	}
	s.Shell.NewWorkspaceLaunch.Set(launch)
	s.NewWorkspaceOpen.Set(true)
}

// OpenWorkspacePane applies the destination after restoring the workspace's saved layout. Avoid reselecting the current session when only changing panes.
func (s *AppState) OpenWorkspacePane(id string, k PaneKind) {
	// The compact layout opens the pane's page alone, without the conversation on the way to it.
	s.Scope.Batch(func() {
		if id != s.SelectedWorkspaceID.GetUntracked() {
			s.SelectWorkspace(id)
		} else {
			s.ActiveNav.Set(NavWorkspace)
		}
		if s.CompactLayout.GetUntracked() {
			s.Shell.leaveOverlays()
		}
		if s.SplitPane.GetUntracked() == k {
			s.CloseSplit()
		}
		s.ActivePane.Set(k)
	})
}

// showPane returns the action that opens the workspace view on pane k.
func showPane(k PaneKind) func(app *AppState) bool {
	return func(app *AppState) bool {
		app.OpenPane(k)
		return true
	}
}

// togglePane returns the action that shows pane k, or leaves it for the pane before it (ShellUIState.TogglePane).
func togglePane(k PaneKind) func(app *AppState) bool {
	return func(app *AppState) bool {
		if app.SelectedWorkspaceID.GetUntracked() == "" || app.ActiveNav.GetUntracked() == NavHome {
			app.OpenPane(k)
			return true
		}
		return app.Shell.TogglePane(k)
	}
}

// paneShown reports whether pane k of the selected workspace is on screen, in the main view or beside it (tracked).
func (s *AppState) paneShown(k PaneKind) bool {
	return s.ActiveNav.Get() == NavWorkspace && (s.ActivePane.Get() == k || s.SplitPane.Get() == k)
}
