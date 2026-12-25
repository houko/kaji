package state

import "strconv"

// Lists the list actions work in: both lists walk, open, finish, snooze and select their rows; Home's alone answers them in place, and the sidebar's alone pins, mutes, renames and archives them.
const (
	listsBoth    = ListHome | ListSidebar
	listsHome    = ListHome
	listsSidebar = ListSidebar
)

// listShortcuts walk Home's list and the sidebar's and decide their rows in place. Each list binds the actions it offers itself while it has the keyboard focus (shortcuts.ListBindings), so the letter keys leave text inputs alone; Run performs an action on Home's list, as the command center's rows do, and the sidebar performs them on its own cursor row (ShellUIState.RunSidebarKey).
var listShortcuts = append([]ShortcutAction{
	{ID: "list.down", Default: "j", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.Move(1) }},
	{ID: "list.up", Default: "k", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.Move(-1) }},
	{ID: "list.open", Default: "enter", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.Open() }},
	{ID: "list.approve", Default: "a", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool { return app.Home.Approve(false) }},
	{ID: "list.approve_always", Default: "shift+a", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool { return app.Home.Approve(true) }},
	{ID: "list.deny", Default: "d", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool { return app.Home.Deny() }},
	{ID: "list.reply", Default: "r", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool {
		if _, ok := app.Home.selectedUntracked(); !ok || !app.Home.DetailShown.GetUntracked() {
			return false
		}
		app.Home.FocusReply.Set(true)
		return true
	}},
	{ID: "list.done", Default: "e", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.Done() }},
	{ID: "list.snooze", Default: "s", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.Snooze() }},
	{ID: "list.unread", Default: "u", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool { return app.Home.Unread() }},
	{ID: "list.select", Default: "x", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsBoth, Run: func(app *AppState) bool { return app.Home.ToggleMark() }},
	{ID: "list.dispatch", Default: "tab", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool {
		app.Home.FocusDispatch.Set(true)
		return true
	}},
	{ID: "list.pin", Default: "p", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsSidebar, Run: sidebarKey("list.pin")},
	{ID: "list.mute", Default: "m", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsSidebar, Run: sidebarKey("list.mute")},
	{ID: "list.rename", Default: "r", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsSidebar, Run: sidebarKey("list.rename")},
	{ID: "list.archive", Default: "backspace", Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsSidebar, Run: sidebarKey("list.archive")},
}, listOptionShortcuts()...)

// sidebarKey performs list action id on the sidebar's cursor row.
func sidebarKey(id string) func(app *AppState) bool {
	return func(app *AppState) bool { return app.Shell.RunSidebarKey(id) }
}

// listOptionShortcuts pick the options 1 to 9 of the selected row's question.
func listOptionShortcuts() []ShortcutAction {
	out := make([]ShortcutAction, 0, 9)
	for n := 1; n <= 9; n++ {
		out = append(out, ShortcutAction{ID: ListOptionAction(n), Default: strconv.Itoa(n), Group: ShortcutGroupWorkspace, Scope: ScopeList, Lists: listsHome, Run: func(app *AppState) bool { return app.Home.Option(n) }})
	}
	return out
}

// ListOptionAction is the ID of the action that picks option n of the selected row's question.
func ListOptionAction(n int) string { return "list.option." + strconv.Itoa(n) }

// dispatchShortcuts send the task in Home's dispatch bar, whose editor binds them while it has the keyboard focus. Enter dispatches and opens the workspace through the bar's own send.
var dispatchShortcuts = []ShortcutAction{
	{ID: "dispatch.send", Default: "mod+enter", Group: ShortcutGroupComposer, Scope: ScopeDispatch, Run: func(app *AppState) bool { return app.Home.Dispatch(false) }},
	{ID: "dispatch.send.stay", Default: "mod+shift+enter", Group: ShortcutGroupComposer, Scope: ScopeDispatch, Run: func(app *AppState) bool { return app.Home.Dispatch(true) }},
}
