package state

import "strconv"

// attentionShortcuts focus the attention slot and, while it has the focus, decide its card (AttentionSlotState) and step through its cards.
var attentionShortcuts = append([]ShortcutAction{
	{ID: "attention.focus", Default: "mod+shift+a", Group: ShortcutGroupSession, Run: func(app *AppState) bool {
		if len(app.Slot.Cards.GetUntracked()) == 0 && !app.Slot.Open.GetUntracked() {
			return false
		}
		app.Shell.FocusAttentionSlot.Set(true)
		return true
	}},
	{ID: "attention.primary", Default: "enter", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Primary() }},
	{ID: "attention.approve", Default: "a", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Approve(false) }},
	{ID: "attention.approve_always", Default: "shift+a", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Approve(true) }},
	{ID: "attention.deny", Default: "d", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Deny() }},
	{ID: "attention.next", Default: "]", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Step(1) }},
	{ID: "attention.prev", Default: "[", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Step(-1) }},
	{ID: "attention.composer", Default: "tab", Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool {
		app.Shell.FocusComposer.Set(true)
		return true
	}},
}, attentionOptionShortcuts()...)

// attentionOptionShortcuts pick the options 1 to 9 of the question on show.
func attentionOptionShortcuts() []ShortcutAction {
	out := make([]ShortcutAction, 0, 9)
	for n := 1; n <= 9; n++ {
		out = append(out, ShortcutAction{ID: AttentionOptionAction(n), Default: strconv.Itoa(n), Group: ShortcutGroupSession, Scope: ScopeSlot, Run: func(app *AppState) bool { return app.Slot.Option(n) }})
	}
	return out
}

// AttentionOptionAction is the ID of the action that picks option n of the question on show.
func AttentionOptionAction(n int) string { return "attention.option." + strconv.Itoa(n) }
