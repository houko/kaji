package state

// shipShortcuts run the workspace header's Ship primary action.
var shipShortcuts = []ShortcutAction{
	// It works outside text inputs only, so mod+g stays the editor's and the find bar's.
	{ID: "ship.primary", Default: "mod+g", Group: ShortcutGroupWorkspace, Scope: ScopeNotEditing, Run: func(app *AppState) bool {
		// The button is in the desktop header; a compact window shows it in the PR pane only.
		if app.ActiveNav.GetUntracked() != NavWorkspace || app.SelectedWorkspaceID.GetUntracked() == "" || app.CompactLayout.GetUntracked() {
			return false
		}
		app.Ship.PressPrimary.Set(true)
		return true
	}},
}
