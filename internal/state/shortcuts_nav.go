package state

// navShortcuts go to Home, start a task from its dispatch bar, finish the open workspace and move on, and take the last Done, Snooze or Archive back.
var navShortcuts = []ShortcutAction{
	{ID: "workspace.new", Default: "mod+n", Group: ShortcutGroupWorkspace, Run: func(app *AppState) bool {
		app.Home.Show(true)
		return true
	}},
	{ID: "nav.home", Default: "mod+8", Group: ShortcutGroupWorkspace, Run: func(app *AppState) bool {
		app.Home.Show(false)
		return true
	}},
	{ID: "workspace.done_next", Default: "mod+e", Group: ShortcutGroupWorkspace, Scope: ScopeNotEditing, Run: func(app *AppState) bool {
		return app.Shell.DoneAndNext()
	}},
	{ID: "workspace.archive.undo", Default: "mod+z", Group: ShortcutGroupWorkspace, Scope: ScopeNotEditing, Run: func(app *AppState) bool {
		return app.Shell.UndoLast()
	}},
}

// renamedShortcuts maps the IDs of actions that were renamed to their current IDs, so a key the user bound under the old ID stays bound.
var renamedShortcuts = map[string]string{
	"nav.bots": "nav.home",
}

// migrateShortcutOverrides moves overrides stored under a renamed action's old ID to its current ID, unless the current ID has one of its own.
func migrateShortcutOverrides(cur map[string]string) (map[string]string, bool) {
	changed := false
	var next map[string]string
	for old, id := range renamedShortcuts {
		combo, ok := cur[old]
		if !ok {
			continue
		}
		if next == nil {
			next = make(map[string]string, len(cur))
			for k, v := range cur {
				next[k] = v
			}
		}
		delete(next, old)
		if _, has := next[id]; !has {
			next[id] = combo
		}
		changed = true
	}
	if !changed {
		return cur, false
	}
	return next, true
}
