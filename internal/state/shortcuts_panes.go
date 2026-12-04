package state

// paneShortcuts switch the open workspace's pane and find in it.
var paneShortcuts = []ShortcutAction{
	{ID: "pane.find", Default: "mod+f", Group: ShortcutGroupGeneral, Run: func(app *AppState) bool {
		app.PaneFindOpen.Update(func(v bool) bool { return !v })
		return true
	}},

	{ID: "pane.chat", Default: "mod+1", Group: ShortcutGroupPanes, Run: showPane(PaneChat)},
	{ID: "pane.terminal", Default: "mod+2", Group: ShortcutGroupPanes, Run: showPane(PaneTerminal)},
	{ID: "pane.editor", Default: "mod+3", Group: ShortcutGroupPanes, Run: showPane(PaneEditor)},
	{ID: "pane.diff", Default: "mod+4", Group: ShortcutGroupPanes, Run: showPane(PaneDiff)},
	{ID: "pane.git", Default: "mod+5", Group: ShortcutGroupPanes, Run: showPane(PaneGit)},
	{ID: "pane.browser", Default: "mod+6", Group: ShortcutGroupPanes, Run: showPane(PaneBrowser)},
	{ID: "pane.scripts", Default: "mod+7", Group: ShortcutGroupPanes, Run: showPane(PaneScripts)},
}

// showPane returns the action that opens the workspace view on pane k.
func showPane(k PaneKind) func(app *AppState) bool {
	return func(app *AppState) bool {
		app.ActiveNav.Set(NavWorkspace)
		app.ActivePane.Set(k)
		return true
	}
}
