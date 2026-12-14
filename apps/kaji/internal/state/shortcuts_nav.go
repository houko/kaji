package state

import "strconv"

// navShortcuts go to Home, start a task from its dispatch bar, open the sidebar's rows by their place, finish the open workspace and move on, and take the last Done, Snooze or Archive back.
var navShortcuts = append([]ShortcutAction{
	{ID: "nav.back", Live: func(app *AppState) bool { return app.Shell.CanGoBack.Get() && !app.CompactLayout.Get() }, Default: "mod+alt+left", Group: ShortcutGroupGeneral, Run: func(app *AppState) bool { return app.Shell.Navigate(-1) }},
	{ID: "nav.forward", Live: func(app *AppState) bool { return app.Shell.CanGoForward.Get() && !app.CompactLayout.Get() }, Default: "mod+alt+right", Group: ShortcutGroupGeneral, Run: func(app *AppState) bool { return app.Shell.Navigate(1) }},
	{ID: "terminal.dock", Live: func(app *AppState) bool { return app.DockAvailable() }, Default: "alt+f12", Group: ShortcutGroupPanes, Run: func(app *AppState) bool { return app.Shell.ToggleTerminalDock() }},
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
}, jumpShortcuts()...)

// jumpShortcuts open the sidebar's rows 1 to JumpSlots by their place (ShellUIState.JumpToWorkspace) with mod and the row's number, except row 8, as nav.home has mod+8.
func jumpShortcuts() []ShortcutAction {
	out := make([]ShortcutAction, 0, JumpSlots)
	for n := 1; n <= JumpSlots; n++ {
		key := "mod+" + strconv.Itoa(n)
		if n == 8 {
			key = ""
		}
		out = append(out, ShortcutAction{ID: WorkspaceJumpAction(n), Default: key, Group: ShortcutGroupWorkspace, Run: func(app *AppState) bool { return app.Shell.JumpToWorkspace(n) }})
	}
	return out
}

// WorkspaceJumpAction is the ID of the action that opens the sidebar's row n.
func WorkspaceJumpAction(n int) string { return "workspace.jump." + strconv.Itoa(n) }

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
