package state

// composerShortcuts are the composer's actions and session.config, which opens its session configuration menu.
var composerShortcuts = []ShortcutAction{
	// The composer binds these itself (shortcuts.ComposerBindings); Run is the main composer's, which the command center also runs.
	{ID: "composer.stash", Default: "mod+shift+s", Group: ShortcutGroupComposer, Scope: ScopeComposer, Run: func(app *AppState) bool {
		app.Chat.StashComposer()
		return true
	}},
	{ID: "composer.send.background", Default: "mod+shift+enter", Group: ShortcutGroupComposer, Scope: ScopeComposer, Run: func(app *AppState) bool {
		app.SendPromptInBackground(app.ComposerDraft.GetUntracked())
		return true
	}},
	{ID: "composer.send.alternate", Default: "mod+enter", Group: ShortcutGroupComposer, Scope: ScopeComposer, Run: func(app *AppState) bool {
		// Like Return and Send, the key denies a permission on show with the text as the reason.
		if draft := app.ComposerDraft.GetUntracked(); !app.Slot.DenyWithReason(draft) {
			app.SendPromptAlternate(draft)
		}
		return true
	}},
	{ID: "composer.paste.text", Default: "mod+shift+v", Group: ShortcutGroupComposer, Scope: ScopeComposer, Run: func(app *AppState) bool {
		app.PasteComposerText()
		return true
	}},
	// The composer is under every pane of a workspace, so its configuration menu opens wherever the workspace shows.
	{ID: "session.config", Default: "mod+shift+m", Group: ShortcutGroupComposer, Run: func(app *AppState) bool {
		if app.ActiveNav.GetUntracked() != NavWorkspace || app.SelectedWorkspaceID.GetUntracked() == "" {
			return false
		}
		app.Chat.ConfigOpen.Set(true)
		return true
	}},
}
