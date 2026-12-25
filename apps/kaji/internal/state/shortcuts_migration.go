package state

import "strings"

// ChangedDefault is a default key the redesign moved or added, as the What's New sheet compares them for a user who knew the keys before.
type ChangedDefault struct {
	// ActionID is the action whose default changed.
	ActionID string
	// Old is the key the action, or the one it took over (nav.bots for nav.home), had before; "" for an action that had none.
	Old string
	// New is the action's default now, "" while it has none.
	New string
	// Family is the comparison row the action is shown in: FamilyPanes and FamilyJumps gather actions that moved together, any other action has a row of its own under its ID.
	Family string
}

// Families of ChangedDefaults shown as one comparison row each.
const (
	FamilyPanes = "pane.*"
	FamilyJumps = "workspace.jump.*"
)

// ChangedDefaults lists every default key the redesign changed, in the What's New sheet's order: the panes left mod+1..7 for the sidebar's workspaces and took mod+alt+1..7, Home took Bots' mod+8, and the rest are new actions with keys of their own.
var ChangedDefaults = []ChangedDefault{
	{ActionID: "pane.chat", Old: "mod+1", New: "mod+alt+1", Family: FamilyPanes},
	{ActionID: "pane.terminal", Old: "mod+2", New: "mod+alt+2", Family: FamilyPanes},
	{ActionID: "pane.editor", Old: "mod+3", New: "mod+alt+3", Family: FamilyPanes},
	{ActionID: "pane.diff", Old: "mod+4", New: "mod+alt+4", Family: FamilyPanes},
	{ActionID: "pane.git", Old: "mod+5", New: "mod+alt+5", Family: FamilyPanes},
	{ActionID: "pane.browser", Old: "mod+6", New: "mod+alt+6", Family: FamilyPanes},
	{ActionID: "pane.scripts", Old: "mod+7", New: "mod+alt+7", Family: FamilyPanes},
	{ActionID: "workspace.jump.1", New: "mod+1", Family: FamilyJumps},
	{ActionID: "workspace.jump.2", New: "mod+2", Family: FamilyJumps},
	{ActionID: "workspace.jump.3", New: "mod+3", Family: FamilyJumps},
	{ActionID: "workspace.jump.4", New: "mod+4", Family: FamilyJumps},
	{ActionID: "workspace.jump.5", New: "mod+5", Family: FamilyJumps},
	{ActionID: "workspace.jump.6", New: "mod+6", Family: FamilyJumps},
	{ActionID: "workspace.jump.7", New: "mod+7", Family: FamilyJumps},
	{ActionID: "workspace.jump.8", Family: FamilyJumps},
	{ActionID: "workspace.jump.9", New: "mod+9", Family: FamilyJumps},
	{ActionID: "nav.home", Old: "mod+8", New: "mod+8", Family: "nav.home"},
	{ActionID: "ship.primary", New: "mod+g", Family: "ship.primary"},
	{ActionID: "pane.review.toggle", New: "mod+d", Family: "pane.review.toggle"},
	{ActionID: "pane.terminal.toggle", New: "mod+j", Family: "pane.terminal.toggle"},
	{ActionID: "workspace.done_next", New: "mod+e", Family: "workspace.done_next"},
	{ActionID: "workspace.archive.undo", New: "mod+z", Family: "workspace.archive.undo"},
	{ActionID: "attention.focus", New: "mod+shift+a", Family: "attention.focus"},
	{ActionID: "session.config", New: "mod+shift+m", Family: "session.config"},
	{ActionID: "split.review", New: "mod+\\", Family: "split.review"},
	{ActionID: "split.close", New: "mod+w", Family: "split.close"},
}

// legacyKeys is the overrides KeepLegacyKeys writes: the panes back on mod+1..7 and the workspace jumps unassigned, as before the redesign.
func legacyKeys() map[string]string {
	out := map[string]string{}
	for _, c := range ChangedDefaults {
		switch c.Family {
		case FamilyPanes:
			out[c.ActionID] = c.Old
		case FamilyJumps:
			out[c.ActionID] = ""
		}
	}
	return out
}

// KeepLegacyKeys binds the panes to mod+1..7 again and unassigns the workspace jumps, which held those keys, through the shortcut overrides, so Settings → Shortcuts shows and resets them as any other rebind.
func (sh *ShellUIState) KeepLegacyKeys() {
	legacy := legacyKeys()
	sh.updateOverrides(func(next map[string]string) {
		for id, combo := range legacy {
			if a, ok := ShortcutActionByID(id); ok && combo == a.Default {
				delete(next, id)
			} else {
				next[id] = combo
			}
		}
	})
}

// UseNewKeys drops the overrides KeepLegacyKeys wrote, giving the panes and the workspace jumps their defaults back.
func (sh *ShellUIState) UseNewKeys() {
	legacy := legacyKeys()
	sh.updateOverrides(func(next map[string]string) {
		for id := range legacy {
			delete(next, id)
		}
	})
}

// LegacyKeysKept reports whether the panes and the workspace jumps are bound as KeepLegacyKeys binds them (tracked).
func (sh *ShellUIState) LegacyKeysKept() bool {
	for id, combo := range legacyKeys() {
		if !strings.EqualFold(sh.ShortcutCombo(id), combo) {
			return false
		}
	}
	return true
}

// KeymapNoticeDue reports whether the What's New sheet should compare the old keys with the new ones: the user ran a version before them, has not seen the comparison, and rebound none of the changed actions, whose keys therefore moved under their fingers.
func (sh *ShellUIState) KeymapNoticeDue() bool {
	if sh.KeymapNoticeSeen.GetUntracked() {
		return false
	}
	if !sh.OnboardingCompleted.GetUntracked() && sh.LastSeenRelease.GetUntracked() == "" {
		return false
	}
	overrides := sh.ShortcutOverrides.GetUntracked()
	for _, c := range ChangedDefaults {
		if _, ok := overrides[c.ActionID]; ok {
			return false
		}
	}
	return true
}

// updateOverrides edits a copy of the shortcut overrides with edit and stores it.
func (sh *ShellUIState) updateOverrides(edit func(next map[string]string)) {
	_ = sh.ShortcutOverrides.Update(func(cur map[string]string) map[string]string {
		next := make(map[string]string, len(cur))
		for k, v := range cur {
			next[k] = v
		}
		edit(next)
		return next
	})
}
