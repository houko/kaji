package state

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/windowshot"
)

// ActionQuickTask shows and hides the quick task panel.
const ActionQuickTask = "task.quick"

// systemShortcuts work whichever app is in front, through the operating system (ScopeSystem).
var systemShortcuts = joinShortcutActions(
	[]ShortcutAction{systemShortcut(ActionQuickTask, func(sh *ShellUIState) *core.Signal[func()] { return sh.QuickTask })},
	windowPictureShortcut(),
)

// systemShortcut is the action id, which runs what the window that registers its key put into run.
func systemShortcut(id string, run func(*ShellUIState) *core.Signal[func()]) ShortcutAction {
	return ShortcutAction{ID: id, Group: ShortcutGroupGeneral, Scope: ScopeSystem,
		Live: func(app *AppState) bool { return run(app.Shell).Get() != nil },
		Run: func(app *AppState) bool {
			do := run(app.Shell).GetUntracked()
			if do != nil {
				do()
			}
			return do != nil
		}}
}

// windowPictureShortcut is ActionWindowPicture, where Kaji can take pictures of windows.
func windowPictureShortcut() []ShortcutAction {
	if !windowshot.Supported {
		return nil
	}
	return []ShortcutAction{systemShortcut(ActionWindowPicture, func(sh *ShellUIState) *core.Signal[func()] { return sh.WindowPicture })}
}

// SetSystemKey records hk as the registration of the ScopeSystem action id, nil for none.
func (sh *ShellUIState) SetSystemKey(id string, hk *core.HotKey) {
	keys := maps.Clone(sh.SystemKeys.GetUntracked())
	if hk == nil {
		delete(keys, id)
	} else {
		if keys == nil {
			keys = map[string]*core.HotKey{}
		}
		keys[id] = hk
	}
	sh.SystemKeys.Set(keys)
}

// SystemShortcutState is what the operating system answered the key of a ScopeSystem action (tracked): pending while the action has no key or this window registers none.
func (sh *ShellUIState) SystemShortcutState(id string) core.HotKeyState {
	if hk := sh.SystemKeys.Get()[id]; hk != nil {
		return hk.State()
	}
	return core.HotKeyPending
}
