package state

// paneShortcuts switch the open workspace's pane, find in it, and open or close the split beside it.
var paneShortcuts = []ShortcutAction{
	{ID: "pane.find", Default: "mod+f", Group: ShortcutGroupGeneral, Run: func(app *AppState) bool {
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
	{ID: "pane.review.toggle", Default: "mod+d", Group: ShortcutGroupPanes, Run: togglePane(PaneDiff)},
	{ID: "pane.terminal.toggle", Default: "mod+j", Group: ShortcutGroupPanes, Run: togglePane(PaneTerminal)},

	{ID: "split.review", Default: "mod+\\", Group: ShortcutGroupPanes, Run: func(app *AppState) bool { return app.ToggleReviewSplit() }},
	// mod+w is bound only while a split shows, so it closes the window otherwise, as the File menu's Close Window does.
	{ID: "split.close", Default: "mod+w", Group: ShortcutGroupPanes, Live: func(app *AppState) bool { return app.SplitOpen() }, Run: func(app *AppState) bool { return app.CloseSplit() }},
}

// showPane returns the action that opens the workspace view on pane k.
func showPane(k PaneKind) func(app *AppState) bool {
	return func(app *AppState) bool {
		app.ActiveNav.Set(NavWorkspace)
		app.ActivePane.Set(k)
		return true
	}
}

// togglePane returns the action that shows pane k, or leaves it for the pane before it (ShellUIState.TogglePane).
func togglePane(k PaneKind) func(app *AppState) bool {
	return func(app *AppState) bool { return app.Shell.TogglePane(k) }
}
