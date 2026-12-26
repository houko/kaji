package state

import "github.com/nsgo-dev/nsgo/core"

// ActionQuickTask shows and hides the quick task panel.
const ActionQuickTask = "task.quick"

// systemShortcuts work whichever app is in front, through the operating system (ScopeSystem).
var systemShortcuts = []ShortcutAction{
	{ID: ActionQuickTask, Group: ShortcutGroupGeneral, Scope: ScopeSystem,
		Live: func(app *AppState) bool { return app.Shell.QuickTask.Get() != nil },
		Run: func(app *AppState) bool {
			toggle := app.Shell.QuickTask.GetUntracked()
			if toggle != nil {
				toggle()
			}
			return toggle != nil
		}},
}

// SystemShortcutState is what the operating system answered the key of a ScopeSystem action (tracked): pending while the action has no key or this window registers none.
func (sh *ShellUIState) SystemShortcutState(id string) core.HotKeyState {
	if hk := sh.SystemKeys.Get()[id]; hk != nil {
		return hk.State()
	}
	return core.HotKeyPending
}
