package state

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// ShortcutAction is one rebindable keyboard action (Paseo keyboard/actions.ts and keyboard-shortcuts.ts). Default uses OnKey's syntax: "mod" is Command on Apple platforms and Control elsewhere.
type ShortcutAction struct {
	ID      string
	Default string
	// Group is the heading the shortcuts dialog and the command center show the action under.
	Group string
	// Scope is where the action's key works; ScopeGlobal unless set.
	Scope ShortcutScope
	// Lists are the lists a ScopeList action works in: Home's, the sidebar's or both, each of which binds only its own (shortcuts.ListBindings).
	Lists ListKind
	// Live, when set, says whether the action's key is bound now (tracked), so the key does something else while the action has nothing to act on: split.close leaves mod+w to the File menu's Close Window while no split shows.
	Live func(app *AppState) bool
	// InText binds the key in a text input too, though it is one of the keys that move the caret there: the composer has the focus most of the time.
	InText bool
	// Run performs the action and reports whether it applied. An action without one is performed by the shell's dispatcher (internal/ui/shell/actions.go), so an area registers its new actions with their handlers in its own shortcuts_<area>.go.
	Run func(app *AppState) bool
}

// Shortcut groups, as the shortcuts dialog and the command center show them.
const (
	ShortcutGroupGeneral   = "general"
	ShortcutGroupWorkspace = "workspace"
	ShortcutGroupPanes     = "panes"
	ShortcutGroupSession   = "session"
	ShortcutGroupComposer  = "composer"
)

// shortcutGroupOrder is the order ShortcutActions lists the groups in.
var shortcutGroupOrder = []string{ShortcutGroupGeneral, ShortcutGroupWorkspace, ShortcutGroupPanes, ShortcutGroupSession, ShortcutGroupComposer}

// ShortcutScope says where an action's key works. Two actions may share a key only when their scopes never take the same press (Overlaps).
type ShortcutScope uint8

const (
	// ScopeGlobal binds the key in the whole window.
	ScopeGlobal ShortcutScope = iota
	// ScopeNotEditing binds it while no text input has the keyboard focus (core.KeyNotEditing).
	ScopeNotEditing
	// ScopeList binds it while Home's or the sidebar's list has the keyboard focus.
	ScopeList
	// ScopeSlot binds it while an attention slot has the keyboard focus.
	ScopeSlot
	// ScopeReview binds it while the Review pane has the keyboard focus.
	ScopeReview
	// ScopeComposer binds it while the composer has the keyboard focus, ahead of the composer's own keys.
	ScopeComposer
	// ScopeDispatch binds it while Home's dispatch bar has the keyboard focus.
	ScopeDispatch
	// ScopeSystem registers the key with the operating system, which gives it to Kaji whichever app is in front. Its actions have no default, as any would take a key from another app.
	ScopeSystem
)

// ListKind names the lists that bind ScopeList actions; a set of them is their bitwise or.
type ListKind uint8

const (
	// ListHome is Home's triage list.
	ListHome ListKind = 1 << iota
	// ListSidebar is the sidebar's workspace list.
	ListSidebar
)

// ShortcutScopes lists the scopes in the order settings shows them.
var ShortcutScopes = []ShortcutScope{ScopeGlobal, ScopeNotEditing, ScopeList, ScopeSlot, ScopeReview, ScopeComposer, ScopeDispatch, ScopeSystem}

// String names the scope as test IDs spell it.
func (s ShortcutScope) String() string {
	switch s {
	case ScopeNotEditing:
		return "not-editing"
	case ScopeList:
		return "list"
	case ScopeSlot:
		return "slot"
	case ScopeReview:
		return "review"
	case ScopeComposer:
		return "composer"
	case ScopeDispatch:
		return "dispatch"
	case ScopeSystem:
		return "system"
	}
	return "global"
}

// Focused reports whether a focused view binds the scope's keys in its own subtree (shortcuts.ScopedBindings): a list, an attention slot or the Review pane, the only scopes where a key without a modifier may work.
func (s ShortcutScope) Focused() bool {
	return s == ScopeList || s == ScopeSlot || s == ScopeReview
}

// Overlaps reports whether a key bound in s and the same key bound in o can be live for one press, which makes them conflict. A global key is live everywhere, and a system one even outside the app; a key that works outside text inputs is live while a list, a slot or the Review pane has the focus; the focused scopes, the composer and the dispatch bar each have the focus alone.
func (s ShortcutScope) Overlaps(o ShortcutScope) bool {
	switch {
	case s == o, s == ScopeGlobal, o == ScopeGlobal, s == ScopeSystem, o == ScopeSystem:
		return true
	case s == ScopeNotEditing:
		return o.Focused()
	case o == ScopeNotEditing:
		return s.Focused()
	}
	return false
}

// SharesKeysWith reports whether a key bound to a and the same key bound to b can be live for one press, which makes them conflict: their scopes overlap (ShortcutScope.Overlaps), and two list actions both work in one of the lists.
func (a ShortcutAction) SharesKeysWith(b ShortcutAction) bool {
	if !a.Scope.Overlaps(b.Scope) {
		return false
	}
	return a.Scope != ScopeList || b.Scope != ScopeList || a.Lists&b.Lists != 0
}

// Allows reports whether combo may be bound in s. A key without Command, Control, Alt or Meta types text or moves the focus, so only a focused list, slot or Review pane takes one; Escape and the function keys type nothing and are allowed everywhere but in ScopeSystem, which would take them from every other app.
func (s ShortcutScope) Allows(combo string) bool {
	if combo == "" || s.Focused() {
		return true
	}
	parts := strings.Split(strings.ToLower(combo), "+")
	key, mods := parts[len(parts)-1], parts[:len(parts)-1]
	for _, m := range mods {
		switch m {
		case "mod", "ctrl", "alt", "meta":
			return true
		}
	}
	if key == "escape" {
		return s != ScopeSystem
	}
	if s != ScopeSystem && len(key) > 1 && key[0] == 'f' {
		n, err := strconv.Atoi(key[1:])
		return err == nil && n >= 1 && n <= 24
	}
	return false
}

// ShortcutActions lists every action the app binds, in the order settings shows them. Each area registers its actions in a file of its own (shortcuts_<area>.go), joined here and ordered by group.
var ShortcutActions = joinShortcutActions(coreShortcuts, composerShortcuts, navShortcuts, paneShortcuts, shipShortcuts, attentionShortcuts, reviewShortcuts, listShortcuts, dispatchShortcuts, systemShortcuts, chatShortcuts)

// joinShortcutActions concatenates the areas' actions, keeping each group together in shortcutGroupOrder and the areas' order within a group.
func joinShortcutActions(areas ...[]ShortcutAction) []ShortcutAction {
	var out []ShortcutAction
	for _, area := range areas {
		out = append(out, area...)
	}
	slices.SortStableFunc(out, func(a, b ShortcutAction) int {
		return slices.Index(shortcutGroupOrder, a.Group) - slices.Index(shortcutGroupOrder, b.Group)
	})
	return out
}

// coreShortcuts are the actions the shell's dispatcher performs.
var coreShortcuts = []ShortcutAction{
	{ID: "command-center.toggle", Default: "mod+k", Group: ShortcutGroupGeneral},
	{ID: "command-center.files", Default: "mod+p", Group: ShortcutGroupGeneral},
	{ID: "sidebar.toggle.left", Default: "mod+b", Group: ShortcutGroupGeneral},
	{ID: "sidebar.toggle.right", Default: "mod+shift+e", Group: ShortcutGroupGeneral},
	{ID: "view.toggle.focus", Default: "mod+.", Group: ShortcutGroupGeneral},
	{ID: "theme.cycle", Default: "mod+alt+t", Group: ShortcutGroupGeneral},
	{ID: "settings.open", Default: "mod+,", Group: ShortcutGroupGeneral},
	{ID: "shortcuts.dialog.toggle", Default: "mod+/", Group: ShortcutGroupGeneral},
	{ID: "window.new", Default: "mod+shift+n", Group: ShortcutGroupGeneral},
	{ID: "search.chats", Default: "mod+shift+f", Group: ShortcutGroupGeneral},
	{ID: "search.content", Default: "mod+alt+f", Group: ShortcutGroupGeneral},

	{ID: "workspace.navigate.previous", Default: "mod+[", Group: ShortcutGroupWorkspace},
	{ID: "workspace.navigate.next", Default: "mod+]", Group: ShortcutGroupWorkspace},
	{ID: "workspace.navigate.next_attention", Default: "mod+shift+u", Group: ShortcutGroupWorkspace},
	{ID: "workspace.tab.previous", Default: "mod+shift+[", Group: ShortcutGroupWorkspace},
	{ID: "workspace.tab.next", Default: "mod+shift+]", Group: ShortcutGroupWorkspace},
	{ID: "workspace.archive", Default: "mod+shift+backspace", Group: ShortcutGroupWorkspace},
	{ID: "workspace.pin", Default: "mod+shift+p", Group: ShortcutGroupWorkspace},
	{ID: "workspace.terminal.new", Default: "mod+shift+t", Group: ShortcutGroupWorkspace},
	{ID: "file.save", Default: "mod+s", Group: ShortcutGroupWorkspace},
	{ID: "nav.fleet", Default: "mod+0", Group: ShortcutGroupWorkspace},

	{ID: "session.new", Default: "mod+o", Group: ShortcutGroupSession},
	// Escape belongs to fields, menus and dialogs first; it interrupts the session only from the rest of the workspace.
	{ID: "session.interrupt", Default: "escape", Group: ShortcutGroupSession, Scope: ScopeNotEditing},
	{ID: "session.split.toggle", Default: "mod+shift+\\", Group: ShortcutGroupSession},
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

// ShortcutCombo returns the key bound to action id (tracked): its override when set, "" when unassigned or when the user gave its default to another action where both work, else its default.
func (sh *ShellUIState) ShortcutCombo(id string) string {
	overrides := sh.ShortcutOverrides.Get()
	if combo, ok := overrides[id]; ok {
		return combo
	}
	a, _ := ShortcutActionByID(id)
	// A default yields to a key the user gave another action where both work, so a key bound before a later default arrived (mod+9 before workspace.jump.9) keeps doing what the user chose.
	for other, combo := range overrides {
		if b, ok := ShortcutActionByID(other); ok && other != id && a.Default != "" && strings.EqualFold(combo, a.Default) && a.SharesKeysWith(b) {
			return ""
		}
	}
	return a.Default
}

// IsShortcutOverridden reports whether id differs from its default (tracked).
func (sh *ShellUIState) IsShortcutOverridden(id string) bool {
	_, ok := sh.ShortcutOverrides.Get()[id]
	return ok
}

// ShortcutConflict returns the other action already bound to combo where id's key works too (ShortcutAction.SharesKeysWith), or "". Two keys are the same when the platform the app runs on names them alike (core.KeyLabel), so ctrl+k is mod+k outside Apple platforms.
func (sh *ShellUIState) ShortcutConflict(id, combo string) string {
	env := sh.app.Scope.Env()
	os, apple := core.Untracked(sh.app.Scope, env.OS), core.Untracked(sh.app.Scope, env.AppleKeys)
	return sh.shortcutConflictOn(id, combo, os, apple)
}

// shortcutConflictOn is ShortcutConflict with keys named as os names them, apple saying whether "mod" is Command there.
func (sh *ShellUIState) shortcutConflictOn(id, combo string, os core.OS, apple bool) string {
	if combo == "" {
		return ""
	}
	self, _ := ShortcutActionByID(id)
	key := core.KeyLabel(combo, os, apple, "")
	for _, a := range ShortcutActions {
		if a.ID == id || !self.SharesKeysWith(a) {
			continue
		}
		if bound := core.Untracked(sh.app.Scope, func() string { return sh.ShortcutCombo(a.ID) }); bound != "" && core.KeyLabel(bound, os, apple, "") == key {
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
