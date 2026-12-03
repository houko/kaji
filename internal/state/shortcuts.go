package state

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// ShortcutAction is one rebindable keyboard action (Paseo keyboard/actions.ts and keyboard-shortcuts.ts). Default uses OnKey's syntax: "mod" is Command on Apple platforms and Control elsewhere.
type ShortcutAction struct {
	ID      string
	Default string
	Group   string
}

// Shortcut groups, as the settings list shows them.
const (
	ShortcutGroupGeneral   = "general"
	ShortcutGroupWorkspace = "workspace"
	ShortcutGroupPanes     = "panes"
	ShortcutGroupAgent     = "agent"
	// ShortcutGroupComposer actions are bound by the composer itself, while it has the keyboard focus.
	ShortcutGroupComposer = "composer"
)

// ShortcutActions lists every action the app binds, in the order settings shows them.
var ShortcutActions = []ShortcutAction{
	{"command-center.toggle", "mod+k", ShortcutGroupGeneral},
	{"command-center.files", "mod+p", ShortcutGroupGeneral},
	{"sidebar.toggle.left", "mod+b", ShortcutGroupGeneral},
	{"sidebar.toggle.right", "mod+shift+e", ShortcutGroupGeneral},
	{"view.toggle.focus", "mod+.", ShortcutGroupGeneral},
	{"theme.cycle", "mod+alt+t", ShortcutGroupGeneral},
	{"settings.open", "mod+,", ShortcutGroupGeneral},
	{"shortcuts.dialog.toggle", "mod+/", ShortcutGroupGeneral},
	{"window.new", "mod+shift+n", ShortcutGroupGeneral},
	{"search.chats", "mod+shift+f", ShortcutGroupGeneral},
	{"search.content", "mod+alt+f", ShortcutGroupGeneral},
	{"pane.find", "mod+f", ShortcutGroupGeneral},

	{"workspace.new", "mod+n", ShortcutGroupWorkspace},
	{"workspace.navigate.previous", "mod+[", ShortcutGroupWorkspace},
	{"workspace.navigate.next", "mod+]", ShortcutGroupWorkspace},
	{"workspace.navigate.next_attention", "mod+shift+u", ShortcutGroupWorkspace},
	{"workspace.tab.previous", "mod+shift+[", ShortcutGroupWorkspace},
	{"workspace.tab.next", "mod+shift+]", ShortcutGroupWorkspace},
	{"workspace.archive", "mod+shift+backspace", ShortcutGroupWorkspace},
	{"workspace.archive.undo", "", ShortcutGroupWorkspace},
	{"workspace.pin", "mod+shift+p", ShortcutGroupWorkspace},
	{"workspace.terminal.new", "mod+shift+t", ShortcutGroupWorkspace},
	{"file.save", "mod+s", ShortcutGroupWorkspace},
	// Unbound by default, as in Orca, so it takes no chord another action may want.
	{"review.sendNotes", "", ShortcutGroupWorkspace},
	{"nav.fleet", "mod+0", ShortcutGroupWorkspace},
	{"nav.bots", "mod+8", ShortcutGroupWorkspace},

	{"pane.chat", "mod+1", ShortcutGroupPanes},
	{"pane.terminal", "mod+2", ShortcutGroupPanes},
	{"pane.editor", "mod+3", ShortcutGroupPanes},
	{"pane.diff", "mod+4", ShortcutGroupPanes},
	{"pane.git", "mod+5", ShortcutGroupPanes},
	{"pane.browser", "mod+6", ShortcutGroupPanes},
	{"pane.scripts", "mod+7", ShortcutGroupPanes},

	{"agent.new", "mod+o", ShortcutGroupAgent},
	{"agent.interrupt", "escape", ShortcutGroupAgent},
	{"agent.split.toggle", "mod+shift+\\", ShortcutGroupAgent},

	{"composer.stash", "mod+shift+s", ShortcutGroupComposer},
	{"composer.send.background", "mod+shift+enter", ShortcutGroupComposer},
	{"composer.send.alternate", "mod+enter", ShortcutGroupComposer},
	{"composer.paste.text", "mod+shift+v", ShortcutGroupComposer},
}

// ShortcutActionByID returns the action with id.
func ShortcutActionByID(id string) (ShortcutAction, bool) {
	for _, a := range ShortcutActions {
		if a.ID == id {
			return a, true
		}
	}
	return ShortcutAction{}, false
}

// ShortcutCombo returns the key bound to action id (tracked): its override when set, "" when unassigned, else its default.
func (sh *ShellUIState) ShortcutCombo(id string) string {
	if combo, ok := sh.ShortcutOverrides.Get()[id]; ok {
		return combo
	}
	a, _ := ShortcutActionByID(id)
	return a.Default
}

// IsShortcutOverridden reports whether id differs from its default (tracked).
func (sh *ShellUIState) IsShortcutOverridden(id string) bool {
	_, ok := sh.ShortcutOverrides.Get()[id]
	return ok
}

// ShortcutConflict returns the other action already bound to combo, or "".
func (sh *ShellUIState) ShortcutConflict(id, combo string) string {
	if combo == "" {
		return ""
	}
	for _, a := range ShortcutActions {
		if a.ID != id && strings.EqualFold(core.Untracked(sh.app.Scope, func() string { return sh.ShortcutCombo(a.ID) }), combo) {
			return a.ID
		}
	}
	return ""
}

// SetShortcut binds combo to action id; "" unassigns it while keeping its row (Paseo shortcut-override-store set/clear). A combo equal to the default drops the override.
func (sh *ShellUIState) SetShortcut(id, combo string) {
	a, ok := ShortcutActionByID(id)
	if !ok {
		return
	}
	_ = sh.ShortcutOverrides.Update(func(cur map[string]string) map[string]string {
		next := make(map[string]string, len(cur)+1)
		for k, v := range cur {
			next[k] = v
		}
		if combo == a.Default {
			delete(next, id)
		} else {
			next[id] = combo
		}
		return next
	})
}

// ResetShortcut restores id's default combo.
func (sh *ShellUIState) ResetShortcut(id string) {
	_ = sh.ShortcutOverrides.Update(func(cur map[string]string) map[string]string {
		next := make(map[string]string, len(cur))
		for k, v := range cur {
			if k != id {
				next[k] = v
			}
		}
		return next
	})
}

// ResetAllShortcuts drops every override.
func (sh *ShellUIState) ResetAllShortcuts() {
	_ = sh.ShortcutOverrides.Set(map[string]string{})
}

// ComboFromKeyEvent turns a key pressed in the shortcut recorder into OnKey's syntax, or "" for a modifier pressed alone. apple says whether Command is "mod".
func ComboFromKeyEvent(ev core.KeyEvent, apple bool) string {
	key := strings.ToLower(ev.Key)
	switch key {
	case "", "shift", "ctrl", "control", "alt", "meta":
		return ""
	}
	var parts []string
	m := ev.Modifiers
	if apple {
		if m.Control {
			parts = append(parts, "ctrl")
		}
		if m.Alt {
			parts = append(parts, "alt")
		}
		if m.Shift {
			parts = append(parts, "shift")
		}
		if m.Platform {
			parts = append(parts, "mod")
		}
	} else {
		if m.Control {
			parts = append(parts, "mod")
		}
		if m.Alt {
			parts = append(parts, "alt")
		}
		if m.Shift {
			parts = append(parts, "shift")
		}
		if m.Platform {
			parts = append(parts, "meta")
		}
	}
	// Reorder so "mod" leads, as the defaults are written.
	ordered := make([]string, 0, len(parts)+1)
	for _, p := range parts {
		if p == "mod" {
			ordered = append(ordered, p)
		}
	}
	for _, p := range parts {
		if p != "mod" {
			ordered = append(ordered, p)
		}
	}
	return strings.Join(append(ordered, key), "+")
}
